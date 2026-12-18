// Command watchtower-cloud-live proves a cloud thread is live and writable
// from a second client on the real hub. It runs a real cloud turn through
// the TUI's own path (a bound ACP session), attaches a second client to the
// hub stream, answers a pending question, queues a prompt while busy, and
// cancels a run. Every line it prints is a real hub reply.
//
// Run with the project's credentials in the environment:
//
//	go run ./artifacts/watchtower-cloud-live -data /tmp/wt-live -out artifacts/watchtower-cloud-live/live-proof.txt
package main

import (
	"context"
	"encoding/json"
	"flag"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"github.com/charmbracelet/crush/internal/agent/notify"
	"github.com/charmbracelet/crush/internal/app"
	"github.com/charmbracelet/crush/internal/cloud"
	"github.com/charmbracelet/crush/internal/config"
	"github.com/charmbracelet/crush/internal/db"
	"github.com/charmbracelet/crush/internal/pubsub"
	"github.com/charmbracelet/crush/internal/question"
	"github.com/charmbracelet/crush/internal/skills"
	"github.com/charmbracelet/crush/internal/watchtower"
	"github.com/charmbracelet/crush/internal/workspace"
)

type logger struct {
	mu sync.Mutex
	f  *os.File
}

func (l *logger) line(format string, args ...any) {
	l.mu.Lock()
	defer l.mu.Unlock()
	text := fmt.Sprintf("%s %s", time.Now().UTC().Format("15:04:05.000"), fmt.Sprintf(format, args...))
	fmt.Println(text)
	if l.f != nil {
		_, _ = l.f.WriteString(text + "\n")
	}
}

func main() {
	dataDir := flag.String("data", "", "data directory for this run")
	outPath := flag.String("out", "", "capture file for the proof log")
	prompt := flag.String("prompt", "Use the bash tool to run exactly this command: `sleep 20; echo WATCHTOWER-LIVE-PROOF`. Do not inspect any repository or run any other command first. After it finishes, reply with the single word DONE.", "first prompt")
	queuePrompt := flag.String("queue-prompt", "After that, reply with the single word QUEUED. Do not use any tools.", "prompt sent while the run is busy")
	cancelPrompt := flag.String("cancel-prompt", "Use the bash tool to run exactly this command: `sleep 60; echo CANCEL-ME`. Do not inspect any repository. After it finishes, reply with the single word DONE.", "prompt for the cancel run")
	timeout := flag.Duration("timeout", 8*time.Minute, "overall timeout")
	skipCancel := flag.Bool("skip-cancel", false, "skip the cancel phase")
	flag.Parse()

	var logFile *os.File
	if *outPath != "" {
		if err := os.MkdirAll(filepath.Dir(*outPath), 0o755); err != nil {
			fmt.Fprintf(os.Stderr, "output dir: %v\n", err)
			os.Exit(1)
		}
		f, err := os.Create(*outPath)
		if err != nil {
			fmt.Fprintf(os.Stderr, "output file: %v\n", err)
			os.Exit(1)
		}
		defer f.Close()
		logFile = f
	}
	log := &logger{f: logFile}
	defaultQueuePrompt = *queuePrompt
	ctx, cancel := context.WithTimeout(context.Background(), *timeout)
	defer cancel()

	if strings.TrimSpace(os.Getenv("DECA_API_KEY")) == "" && cloud.SessionCredential() == "" {
		log.line("no credential: set DECA_API_KEY or run star login")
		os.Exit(1)
	}
	log.line("env: base=%s api_key_set=%v model=%q base_model=%q model_key_set=%v", cloud.APIBaseURL(),
		os.Getenv("DECA_API_KEY") != "", os.Getenv("DECA_MODEL"), os.Getenv("DECA_MODEL_BASE_URL"), os.Getenv("DECA_MODEL_API_KEY") != "")
	log.line("host=%s", hostname())

	cwd, err := os.Getwd()
	must(err, "working directory")
	store, err := config.Init(ctx, cwd, *dataDir, false)
	must(err, "config")
	conn, err := db.Connect(ctx, store.Config().Options.DataDirectory)
	must(err, "database")
	instance := app.New(ctx, conn, store, skills.NewManager(nil, nil, nil))
	defer instance.Shutdown()
	must(instance.InitCoderAgentNonInteractive(ctx), "agent")
	// The cached default model provider (Hyper) reads HF_TOKEN. Drop it
	// after the local agent is up so the cloud turn falls back to the
	// DECA_MODEL trio from the environment, which points at the Deca gateway.
	_ = os.Unsetenv("HF_TOKEN")

	hub := cloud.NewClient(cloud.APIBaseURL(), os.Getenv("DECA_API_KEY"), "")
	ws := workspace.NewAppWorkspace(instance, store)
	completions := instance.RunCompletions().Subscribe(ctx)

	// First cloud turn through the terminal's own path. A cold cloud
	// runner can take longer than the client's initialize timeout; the
	// retry runs in the same thread so the hub binds the new run there.
	sess, err := instance.Sessions.Create(ctx, "watchtower live proof")
	must(err, "session")
	log.line("session=%s selected=%s/%s thread_signed_in=%v", sess.ID, ws.AgentSessionModel(sess.ID).ModelCfg.Provider, ws.AgentSessionModel(sess.ID).ModelCfg.Model, instance.Threads != nil && instance.Threads.SignedIn())
	start := time.Now()
	must(ws.AgentRunCloud(ctx, sess.ID, *prompt), "start first cloud turn")
	log.line("first turn started; waiting for completion")
	threadID := waitThreadID(ctx, log, instance, sess.ID)
	log.line("thread_id=%s", threadID)

	// The second client attaches after the terminal's own turn starts,
	// exactly like Watchtower opened while a run is going.
	watchCtx, stopWatch := context.WithCancel(ctx)
	var watchWG sync.WaitGroup
	watchWG.Add(1)
	go func() {
		defer watchWG.Done()
		watchThread(watchCtx, log, hub, threadID, func() {
			go func() {
				res, err := hub.HubPrompt(watchCtx, threadID, defaultQueuePrompt)
				data, _ := json.Marshal(res)
				if err != nil {
					log.line("[prompt while busy] error=%v", err)
					return
				}
				log.line("[prompt while busy] %s", data)
			}()
		})
	}()
	runErr := waitCompletion(ctx, log, completions, sess.ID)
	for attempt := 2; attempt <= 4 && strings.Contains(runErr, "initialize failed"); attempt++ {
		log.line("first turn failed before the runner was ready (%q); retry %d in the same thread", runErr, attempt)
		must(ws.AgentRunCloud(ctx, sess.ID, *prompt), "retry first cloud turn")
		runErr = waitCompletion(ctx, log, completions, sess.ID)
	}
	log.line("first turn done in %.1fs error=%q run_state=%s", time.Since(start).Seconds(), runErr, instance.Threads.RunState(sess.ID))

	// Let the hub deliver the queued prompt and finish the continuation.
	deadline := time.Now().Add(150 * time.Second)
	for time.Now().Before(deadline) {
		st, serr := hub.HubThreadState(ctx, threadID)
		if serr == nil {
			terminal := st.State == "done" || st.State == "failed" || st.State == "stopped"
			if terminal && len(st.QueuedPrompts) == 0 {
				break
			}
		}
		time.Sleep(2 * time.Second)
	}
	state, err := hub.HubThreadState(ctx, threadID)
	if err == nil {
		data, _ := json.Marshal(state)
		log.line("[state after first] %s", data)
	}
	// Honest error check: with no pending question the hub must refuse,
	// and the client must show that refusal instead of claiming success.
	if _, aerr := hub.HubAnswer(ctx, threadID, "", map[string]any{"question_id": "none", "answer": "none"}); aerr != nil {
		log.line("[answer no pending] %v", aerr)
	}
	stopWatch()
	watchWG.Wait()
	if *skipCancel {
		log.line("proof=done (cancel skipped)")
		return
	}

	// Second turn: cancel it from the second client once the runner is
	// attached, while the run is going.
	sess2, err := instance.Sessions.Create(ctx, "watchtower live cancel")
	must(err, "session 2")
	log.line("session2=%s selected=%s/%s", sess2.ID, ws.AgentSessionModel(sess2.ID).ModelCfg.Provider, ws.AgentSessionModel(sess2.ID).ModelCfg.Model)
	start2 := time.Now()
	watch2Ctx, stopWatch2 := context.WithCancel(ctx)
	var wg2 sync.WaitGroup
	cancelNow := make(chan struct{})
	thread2 := ""
	startWatch2 := func(tid string) {
		wg2.Add(1)
		go func() {
			defer wg2.Done()
			select {
			case <-cancelNow:
			case <-watch2Ctx.Done():
				return
			}
			st, serr := hub.HubThreadState(watch2Ctx, tid)
			if serr == nil {
				log.line("[cancel] prompt in flight: live=%v attached=%v state=%s; asking the hub to cancel", st.Live, st.Attached, st.State)
			}
			res, cerr := hub.HubCancel(watch2Ctx, tid)
			data, _ := json.Marshal(res)
			if cerr != nil {
				log.line("[cancel] error=%v", cerr)
			} else {
				log.line("[cancel] %s", data)
			}
		}()
		wg2.Add(1)
		go func() {
			defer wg2.Done()
			var once sync.Once
			watchThread(watch2Ctx, log, hub, tid, func() {
				once.Do(func() { close(cancelNow) })
			})
		}()
	}
	var runErr2 string
	for attempt := 1; attempt <= 4; attempt++ {
		err := ws.AgentRunCloud(ctx, sess2.ID, *cancelPrompt)
		if err != nil {
			runErr2 = err.Error()
		} else {
			if thread2 == "" {
				log.line("cancel turn started")
				thread2 = waitThreadID(ctx, log, instance, sess2.ID)
				log.line("thread2_id=%s", thread2)
				startWatch2(thread2)
			}
			runErr2 = waitCompletion(ctx, log, completions, sess2.ID)
		}
		if strings.Contains(runErr2, "initialize failed") {
			log.line("cancel turn failed before the runner was ready (%q); retry %d in the same thread", runErr2, attempt+1)
			continue
		}
		break
	}
	log.line("cancel turn finished in %.1fs error=%q run_state=%s", time.Since(start2).Seconds(), runErr2, instance.Threads.RunState(sess2.ID))
	st2, serr := hub.HubThreadState(ctx, thread2)
	if serr == nil {
		data, _ := json.Marshal(st2)
		log.line("[state after cancel] %s", data)
	}
	stopWatch2()
	wg2.Wait()
	log.line("proof=done")
}

func hostname() string {
	h, _ := os.Hostname()
	return h
}

// waitThreadID waits for the recorder to write the session's thread cursor.
func waitThreadID(ctx context.Context, log *logger, instance *app.App, sessionID string) string {
	path := filepath.Join(instance.Config().Options.DataDirectory, "threads", sessionID+".json")
	for ctx.Err() == nil {
		if data, err := os.ReadFile(path); err == nil {
			var cur struct {
				ThreadID string `json:"thread_id"`
			}
			if json.Unmarshal(data, &cur) == nil && cur.ThreadID != "" {
				return cur.ThreadID
			}
		}
		time.Sleep(100 * time.Millisecond)
	}
	log.line("timed out waiting for the thread cursor")
	os.Exit(2)
	return ""
}

func waitCompletion(ctx context.Context, log *logger, completions <-chan pubsub.Event[notify.RunComplete], sessionID string) string {
	for {
		select {
		case <-ctx.Done():
			return "timeout waiting for completion"
		case event, ok := <-completions:
			if !ok {
				return "completion channel closed"
			}
			run := event.Payload
			if run.SessionID != sessionID {
				continue
			}
			log.line("[complete] session=%s cancelled=%v error=%q", short(sessionID), run.Cancelled, run.Error)
			return run.Error
		}
	}
}

func watchThread(ctx context.Context, log *logger, hub *cloud.Client, threadID string, onPrompt func()) {
	var mu sync.Mutex
	answered := map[string]bool{}
	lastKey := ""
	lastWT := ""
	var promptOnce sync.Once

	handleState := func(state cloud.HubState) {
		mu.Lock()
		defer mu.Unlock()
		queuedKey := ""
		for _, q := range state.QueuedPrompts {
			queuedKey += q.ID + ":" + q.Text + "|"
		}
		key := fmt.Sprintf("%s|%v|%v|%s", state.State, state.Live, state.Attached, queuedKey)
		if key != lastKey {
			lastKey = key
			log.line("[state] thread=%s run=%s state=%s run_state=%v live=%v attached=%v queued=%d",
				threadID, short(state.RunID), state.State, state.RunState, state.Live, state.Attached, len(state.QueuedPrompts))
			if len(state.QueuedPrompts) > 0 {
				if data, err := json.Marshal(state.QueuedPrompts); err == nil {
					log.line("[queued_prompts] %s", data)
				}
			}
		}
		if state.PendingQuestion != nil && string(state.PendingQuestion) != "null" {
			answerQuestion(log, hub, threadID, state.RunID, state.PendingQuestion, answered)
		}
	}

	// Poll the question route as a fallback so a missed stream frame cannot
	// hide a pending question.
	pollCtx, stopPoll := context.WithCancel(ctx)
	defer stopPoll()
	go func() {
		t := time.NewTicker(600 * time.Millisecond)
		defer t.Stop()
		for {
			select {
			case <-pollCtx.Done():
				return
			case <-t.C:
				info, err := hub.HubGetQuestion(pollCtx, threadID)
				if err != nil {
					continue
				}
				if raw := info.Pending(); raw != nil {
					runID := ""
					if info.RunID != nil {
						runID, _ = info.RunID.(string)
					}
					answerQuestion(log, hub, threadID, runID, raw, answered)
				}
				// Also check the cloud thread through the Watchtower service:
				// this is the same snapshot the screen draws.
				svc := watchtower.New(watchtower.AccountFromEnv(), nil, "", "", "")
				snap := svc.Refresh(pollCtx)
				for _, row := range snap.Sessions {
					if row.ThreadID == threadID {
						qtext := ""
						if row.Question != nil && len(row.Question.Questions) > 0 {
							qtext = row.Question.Questions[0].Text
						}
						wtKey := fmt.Sprintf("%s|%v|%v|%d|%s", row.State, row.Live, row.Attached, len(row.Queued), qtext)
						if wtKey != lastWT {
							lastWT = wtKey
							log.line("[watchtower] id=%s state=%s live=%v attached=%v queued=%d question=%q", short(row.ID), row.State, row.Live, row.Attached, len(row.Queued), qtext)
						}
					}
				}
				if snap.AccountErr != "" {
					log.line("[watchtower] account_err=%s", snap.AccountErr)
				}
			}
		}
	}()

	// One HubStream for the whole watch: it keeps the last cursor across
	// reconnects and pauses after an "end" frame, so events are never skipped.
	stream := hub.NewHubStream(threadID, "")
	defer stream.Close()
	for ctx.Err() == nil {
		ev, err := stream.Next(ctx)
		if err != nil {
			return
		}
		data := string(ev.Data)
		if len(data) > 1200 {
			data = data[:1200] + "…"
		}
		log.line("[stream] id=%s cursor=%s event=%s data=%s", ev.ID, stream.Cursor(), ev.Event, data)
		if ev.Event == "prompt" && onPrompt != nil {
			var p struct {
				RequestID string `json:"request_id"`
			}
			if json.Unmarshal(ev.Data, &p) == nil && p.RequestID != "" && !strings.HasPrefix(p.RequestID, "deca-hub-") {
				promptOnce.Do(onPrompt)
			}
		}
		if state, ok := cloud.ParseHubState(ev.Data); ok {
			handleState(state)
		}
		if inner, ok := cloud.ParseHubState(innerState(ev.Data)); ok {
			handleState(inner)
		}
	}
}

// defaultQueuePrompt is set from the flag before watchThread starts.
var defaultQueuePrompt = "After that, reply with the single word QUEUED. Do not use any tools."

func innerState(data json.RawMessage) json.RawMessage {
	// Some frames wrap the state under "state" as an object; keep the raw
	// frame for parsing in that case.
	var probe map[string]json.RawMessage
	if json.Unmarshal(data, &probe) != nil {
		return nil
	}
	if raw, ok := probe["state"]; ok && strings.HasPrefix(strings.TrimSpace(string(raw)), "{") {
		return data
	}
	return nil
}

func answerQuestion(log *logger, hub *cloud.Client, threadID, runID string, raw json.RawMessage, answered map[string]bool) {
	mu := &answerMu
	mu.Lock()
	defer mu.Unlock()
	q := cloud.ParseHubQuestion(raw)
	if q == nil {
		log.line("[question] unparsed: %s", truncate(string(raw), 800))
		return
	}
	key := q.ID + "|" + q.Method + "|" + q.Prompt
	if answered[key] {
		return
	}
	answered[key] = true
	qjson, _ := json.Marshal(q)
	log.line("[question] thread=%s run=%s parsed=%s raw=%s", threadID, short(runID), qjson, truncate(string(raw), 1200))
	req := watchtower.QuestionFromHub(q, threadID, runID)
	if req != nil && len(req.Questions) > 0 {
		rj, _ := json.Marshal(req.Questions[0])
		log.line("[question] watchtower form=%s", rj)
	}
	ans := question.Answer{}
	if len(q.Options) > 0 {
		chosen := q.Options[0].ID
		for _, opt := range q.Options {
			text := strings.ToLower(opt.Kind + " " + opt.ID + " " + opt.Label)
			if strings.Contains(text, "allow") || strings.Contains(text, "once") || strings.Contains(text, "accept") {
				chosen = opt.ID
				break
			}
		}
		ans.SelectedIDs = []string{chosen}
	} else {
		ans.FillInText = "yes"
	}
	body := watchtower.HubAnswerFor(q, ans)
	bodyJSON, _ := json.Marshal(body)
	log.line("[answer] posting %s", bodyJSON)
	callCtx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	res, err := hub.HubAnswer(callCtx, threadID, runID, body)
	if err != nil {
		log.line("[answer] error=%v", err)
		return
	}
	data, _ := json.Marshal(res)
	log.line("[answer] reply=%s", data)
}

var answerMu sync.Mutex

func truncate(s string, n int) string {
	if len(s) <= n {
		return s
	}
	return s[:n] + "..."
}

func short(id string) string {
	if len(id) > 8 {
		return id[:8]
	}
	return id
}

func must(err error, what string) {
	if err != nil {
		fmt.Fprintf(os.Stderr, "%s: %v\n", what, err)
		os.Exit(1)
	}
}
