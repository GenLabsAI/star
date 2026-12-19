package backfill

import (
	"context"
	"database/sql"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/charmbracelet/crush/internal/db"
	"github.com/charmbracelet/crush/internal/knowledge"
	"github.com/charmbracelet/crush/internal/memory"
	"github.com/charmbracelet/crush/internal/message"
	"github.com/charmbracelet/crush/internal/session"
	"github.com/charmbracelet/crush/internal/threads"
	"github.com/stretchr/testify/require"
)

// fakeAccount is a small in-memory copy of the account routes the
// backfill uses: thread create/get, event append, run create/patch and
// memory note put.
type fakeAccount struct {
	mu       sync.Mutex
	threads  map[string]threads.Thread
	events   map[string][]threads.Event
	runs     map[string]threads.Run
	notes    map[string]string // scope/project/name -> body
	requests int
	nextID   int
}

func newFakeAccount(t *testing.T) (*fakeAccount, *httptest.Server) {
	t.Helper()
	f := &fakeAccount{
		threads: map[string]threads.Thread{},
		events:  map[string][]threads.Event{},
		runs:    map[string]threads.Run{},
		notes:   map[string]string{},
	}
	server := httptest.NewServer(f)
	t.Cleanup(server.Close)
	return f, server
}

func fakeJSON(w http.ResponseWriter, status int, payload any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(payload)
}

func (f *fakeAccount) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.requests++
	path := r.URL.Path
	switch {
	case path == "/deca/v1/threads" && r.Method == http.MethodPost:
		var body struct {
			ProjectKey string `json:"project_key"`
			Source     string `json:"source"`
			Title      string `json:"title"`
		}
		if err := json.NewDecoder(r.Body).Decode(&body); err != nil || body.ProjectKey == "" {
			fakeJSON(w, http.StatusBadRequest, map[string]any{"error": "project_key is required"})
			return
		}
		if body.Source == "" {
			body.Source = "local"
		}
		f.nextID++
		thread := threads.Thread{
			ID:         "thread-" + strconv.Itoa(f.nextID),
			ProjectKey: body.ProjectKey,
			Source:     body.Source,
			Title:      body.Title,
			State:      "active",
		}
		f.threads[thread.ID] = thread
		fakeJSON(w, http.StatusCreated, map[string]any{"thread": thread})
	case strings.HasPrefix(path, "/deca/v1/threads/") && strings.HasSuffix(path, "/events") && r.Method == http.MethodPost:
		threadID := strings.TrimSuffix(strings.TrimPrefix(path, "/deca/v1/threads/"), "/events")
		if _, ok := f.threads[threadID]; !ok {
			fakeJSON(w, http.StatusNotFound, map[string]any{"error": "not found"})
			return
		}
		var body struct {
			Events []struct {
				Sequence int64          `json:"sequence"`
				Kind     string         `json:"kind"`
				Payload  map[string]any `json:"payload"`
			} `json:"events"`
		}
		if err := json.NewDecoder(r.Body).Decode(&body); err != nil || len(body.Events) == 0 {
			fakeJSON(w, http.StatusBadRequest, map[string]any{"error": "events are required"})
			return
		}
		existing := f.events[threadID]
		last := int64(0)
		if len(existing) > 0 {
			last = existing[len(existing)-1].Sequence
		}
		for i, event := range body.Events {
			if event.Sequence <= last {
				fakeJSON(w, http.StatusConflict, map[string]any{
					"reason":  "stale",
					"current": map[string]any{"last_sequence": last},
				})
				return
			}
			if i > 0 && event.Sequence <= body.Events[i-1].Sequence {
				fakeJSON(w, http.StatusBadRequest, map[string]any{"error": "sequences must go up"})
				return
			}
			payload, _ := json.Marshal(event.Payload)
			f.events[threadID] = append(f.events[threadID], threads.Event{
				ID:        int64(len(existing) + i + 1),
				ThreadID:  threadID,
				Sequence:  event.Sequence,
				Kind:      event.Kind,
				Payload:   payload,
				CreatedAt: time.Now().UTC().Format(time.RFC3339),
			})
			last = event.Sequence
		}
		fakeJSON(w, http.StatusOK, map[string]any{
			"appended":      len(body.Events),
			"last_sequence": last,
		})
	case strings.HasPrefix(path, "/deca/v1/threads/") && strings.HasSuffix(path, "/runs") && r.Method == http.MethodPost:
		threadID := strings.TrimSuffix(strings.TrimPrefix(path, "/deca/v1/threads/"), "/runs")
		if _, ok := f.threads[threadID]; !ok {
			fakeJSON(w, http.StatusNotFound, map[string]any{"error": "not found"})
			return
		}
		var body struct {
			Machine string `json:"machine"`
			Model   string `json:"model"`
		}
		_ = json.NewDecoder(r.Body).Decode(&body)
		f.nextID++
		run := threads.Run{
			ID:       "run-" + strconv.Itoa(f.nextID),
			ThreadID: threadID,
			Machine:  body.Machine,
			Model:    body.Model,
			State:    threads.RunCreated,
		}
		f.runs[run.ID] = run
		fakeJSON(w, http.StatusCreated, map[string]any{"run": run, "run_token": ""})
	case strings.HasPrefix(path, "/deca/v1/threads/") && r.Method == http.MethodGet:
		threadID := strings.TrimPrefix(path, "/deca/v1/threads/")
		thread, ok := f.threads[threadID]
		if !ok {
			fakeJSON(w, http.StatusNotFound, map[string]any{"error": "not found"})
			return
		}
		events := append([]threads.Event{}, f.events[threadID]...)
		last := int64(0)
		if len(events) > 0 {
			last = events[len(events)-1].Sequence
		}
		runs := []threads.Run{}
		for _, run := range f.runs {
			if run.ThreadID == threadID {
				runs = append(runs, run)
			}
		}
		fakeJSON(w, http.StatusOK, map[string]any{
			"thread":        thread,
			"runs":          runs,
			"events":        events,
			"last_sequence": last,
		})
	case strings.HasPrefix(path, "/deca/v1/runs/") && r.Method == http.MethodPatch:
		runID := strings.TrimPrefix(path, "/deca/v1/runs/")
		run, ok := f.runs[runID]
		if !ok {
			fakeJSON(w, http.StatusNotFound, map[string]any{"error": "not found"})
			return
		}
		var body struct {
			State string `json:"state"`
		}
		if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
			fakeJSON(w, http.StatusBadRequest, map[string]any{"error": "JSON body required"})
			return
		}
		run.State = body.State
		if body.State == threads.RunDone || body.State == threads.RunFailed || body.State == threads.RunStopped {
			run.EndedAt = time.Now().UTC().Format(time.RFC3339)
		}
		f.runs[runID] = run
		fakeJSON(w, http.StatusOK, map[string]any{"run": run})
	case strings.HasPrefix(path, "/deca/v1/memory/") && r.Method == http.MethodPut:
		name, err := url.PathUnescape(strings.TrimPrefix(path, "/deca/v1/memory/"))
		if err != nil {
			fakeJSON(w, http.StatusBadRequest, map[string]any{"error": "bad name"})
			return
		}
		var body struct {
			Scope      string `json:"scope"`
			ProjectKey string `json:"project_key"`
			Body       string `json:"body"`
			Mode       string `json:"mode"`
		}
		if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
			fakeJSON(w, http.StatusBadRequest, map[string]any{"error": "JSON body required"})
			return
		}
		// Same shape check as the real account memory API.
		if body.Scope == "repo" && !regexp.MustCompile(`^[a-z0-9][a-z0-9._-]*(?:/[a-z0-9][a-z0-9._-]*){2,}$`).MatchString(body.ProjectKey) {
			fakeJSON(w, http.StatusBadRequest, map[string]any{"error": "project_key must look like host/owner/name"})
			return
		}
		key := body.Scope + "/" + body.ProjectKey + "/" + name
		if existing, ok := f.notes[key]; ok && body.Mode == "create" {
			fakeJSON(w, http.StatusConflict, map[string]any{
				"reason":  "exists",
				"current": map[string]any{"body": existing, "version": 1},
			})
			return
		}
		f.notes[key] = body.Body
		fakeJSON(w, http.StatusOK, map[string]any{
			"name":       name,
			"version":    1,
			"updated_at": time.Now().UTC().Format(time.RFC3339),
		})
	default:
		fakeJSON(w, http.StatusNotFound, map[string]any{"error": "not found"})
	}
}

type testEnv struct {
	ctx        context.Context
	conn       *sql.DB
	dataDir    string
	projectDir string
	sessSvc    session.Service
	msgSvc     message.Service
	fake       *fakeAccount
	threads    *threads.Client
	memory     *memory.RemoteClient
	notePath   string
	noteBody   string
}

// openBackfillEnv builds a local workspace database with one session, two
// messages (one user turn) and one repo memory note. The folder has no git
// remote on purpose.
func openBackfillEnv(t *testing.T) (*testEnv, func(bool) Options) {
	t.Helper()
	ctx := context.Background()
	root := t.TempDir()
	t.Setenv("CRUSH_GLOBAL_DATA", filepath.Join(root, "global"))
	t.Setenv("XDG_DATA_HOME", filepath.Join(root, "xdg"))
	t.Setenv("DECA_SESSION_ID", "")
	t.Setenv("DECA_API_KEY", "")

	projectDir := filepath.Join(root, "project")
	dataDir := filepath.Join(projectDir, ".crush")
	require.NoError(t, os.MkdirAll(projectDir, 0o755))
	// A real git repo with no origin: the folder has no remote, even when
	// the test temp dir sits inside another repository.
	initGit := exec.Command("git", "-C", projectDir, "init", "-q")
	require.NoError(t, initGit.Run())
	require.NoError(t, os.MkdirAll(dataDir, 0o755))

	conn, err := db.Connect(ctx, dataDir)
	require.NoError(t, err)
	t.Cleanup(func() { _ = db.Release(dataDir) })

	sessSvc := session.NewService(db.New(conn), conn)
	msgSvc := message.NewService(db.New(conn))
	sess, err := sessSvc.Create(ctx, "Fix the checkout")
	require.NoError(t, err)
	_, err = msgSvc.Create(ctx, sess.ID, message.CreateMessageParams{
		Role:  message.User,
		Parts: []message.ContentPart{message.TextContent{Text: "The checkout button is dead"}},
	})
	require.NoError(t, err)
	_, err = msgSvc.Create(ctx, sess.ID, message.CreateMessageParams{
		Role:  message.Assistant,
		Model: "deca-2.6-mini",
		Parts: []message.ContentPart{message.TextContent{Text: "Found the handler."}},
	})
	require.NoError(t, err)
	// Keep a deterministic order even when both rows share a second.
	_, err = conn.ExecContext(ctx, `UPDATE messages SET created_at = CASE role WHEN 'user' THEN 1000 ELSE 1001 END`)
	require.NoError(t, err)

	noteBody := "Never run go test ./... here."
	_, err = knowledge.NewStoreAt(filepath.Join(dataDir, knowledge.DirName)).Add("test-command", noteBody)
	require.NoError(t, err)

	fake, server := newFakeAccount(t)
	threadClient := threads.NewClient(server.URL, "sid-test", "")
	memClient := memory.NewRemoteClient(server.URL, "sid-test")
	memClient.SessionID = "sid-test"

	env := &testEnv{
		ctx:        ctx,
		conn:       conn,
		dataDir:    dataDir,
		projectDir: projectDir,
		sessSvc:    sessSvc,
		msgSvc:     msgSvc,
		fake:       fake,
		threads:    threadClient,
		memory:     memClient,
		notePath:   filepath.Join(dataDir, knowledge.DirName, "test-command.md"),
		noteBody:   noteBody,
	}
	makeOptions := func(dryRun bool) Options {
		return Options{
			DataDir:    dataDir,
			ProjectDir: projectDir,
			Machine:    "test-box",
			DryRun:     dryRun,
			Threads:    threadClient,
			Memory:     memClient,
		}
	}
	return env, makeOptions
}

// TestDryRunShowsCountsAndSendsNothing is the dry-run rule: counts are
// shown, no request is sent, and no local record or file is written.
func TestDryRunShowsCountsAndSendsNothing(t *testing.T) {
	env, makeOptions := openBackfillEnv(t)
	result, err := Run(env.ctx, env.conn, makeOptions(true))
	require.NoError(t, err)
	require.True(t, result.DryRun)
	require.Equal(t, 1, result.Sessions)
	require.Equal(t, 1, result.SessionsToCopy)
	require.Equal(t, 2, result.Messages)
	require.Equal(t, 2, result.MessagesToCopy)
	require.Equal(t, 1, result.Turns)
	require.Equal(t, 1, result.TurnsToCopy)
	require.Equal(t, 1, result.Notes)
	require.Equal(t, 1, result.NotesToCopy)
	require.Zero(t, result.CopiedSessions)
	require.Zero(t, result.CopiedMessages)
	require.Zero(t, result.CopiedRuns)
	require.Zero(t, result.CopiedNotes)

	env.fake.mu.Lock()
	require.Zero(t, env.fake.requests, "a dry run sends nothing")
	require.Empty(t, env.fake.threads)
	require.Empty(t, env.fake.notes)
	env.fake.mu.Unlock()

	var records int
	require.NoError(t, env.conn.QueryRowContext(env.ctx, `SELECT COUNT(*) FROM account_backfill`).Scan(&records))
	require.Zero(t, records, "a dry run writes no backfill record")
	var mappings int
	require.NoError(t, env.conn.QueryRowContext(env.ctx, `SELECT COUNT(*) FROM thread_sessions`).Scan(&mappings))
	require.Zero(t, mappings, "a dry run writes no thread mapping")

	note, err := os.ReadFile(env.notePath)
	require.NoError(t, err)
	require.Equal(t, env.noteBody+"\n", string(note))
}

// TestBackfillTwiceCreatesNoDuplicates is the double-run and local-copy
// rules: one run copies everything once, a second run sends nothing and
// creates no duplicate thread, event, run or note, and local data stays.
func TestBackfillTwiceCreatesNoDuplicates(t *testing.T) {
	env, makeOptions := openBackfillEnv(t)
	ctx := env.ctx

	sessionsBefore, err := env.sessSvc.List(ctx)
	require.NoError(t, err)
	require.Len(t, sessionsBefore, 1)
	messagesBefore, err := env.msgSvc.List(ctx, sessionsBefore[0].ID)
	require.NoError(t, err)
	require.Len(t, messagesBefore, 2)

	first, err := Run(ctx, env.conn, makeOptions(false))
	require.NoError(t, err)
	require.Equal(t, 1, first.CopiedSessions)
	require.Equal(t, 2, first.CopiedMessages)
	require.Equal(t, 1, first.CopiedRuns)
	require.Equal(t, 1, first.CopiedNotes)

	env.fake.mu.Lock()
	require.Len(t, env.fake.threads, 1)
	require.Len(t, env.fake.runs, 1)
	require.Len(t, env.fake.notes, 1)
	var threadID string
	for id := range env.fake.threads {
		threadID = id
	}
	require.Len(t, env.fake.events[threadID], 2)
	for _, run := range env.fake.runs {
		require.Equal(t, threads.RunDone, run.State)
	}
	for key, body := range env.fake.notes {
		require.True(t, strings.HasPrefix(key, "repo/local/"), "a no-remote folder uses the local project key, got %q", key)
		require.Equal(t, env.noteBody+"\n", body)
	}
	env.fake.mu.Unlock()

	// The local record has one row per copied item and the session maps to
	// the thread the live recorder will keep using.
	var records int
	require.NoError(t, env.conn.QueryRowContext(ctx, `SELECT COUNT(*) FROM account_backfill`).Scan(&records))
	require.Equal(t, 5, records)
	var mappedThread string
	require.NoError(t, env.conn.QueryRowContext(ctx, `SELECT thread_id FROM thread_sessions WHERE session_id = ?`, sessionsBefore[0].ID).Scan(&mappedThread))
	require.Equal(t, threadID, mappedThread)

	// Local copies are untouched.
	sessionsAfter, err := env.sessSvc.List(ctx)
	require.NoError(t, err)
	require.Len(t, sessionsAfter, 1)
	require.Equal(t, sessionsBefore[0].ID, sessionsAfter[0].ID)
	require.Equal(t, "Fix the checkout", sessionsAfter[0].Title)
	messagesAfter, err := env.msgSvc.List(ctx, sessionsBefore[0].ID)
	require.NoError(t, err)
	require.Len(t, messagesAfter, 2)
	note, err := os.ReadFile(env.notePath)
	require.NoError(t, err)
	require.Equal(t, env.noteBody+"\n", string(note))

	// Second run: nothing is sent and no duplicate is created.
	env.fake.mu.Lock()
	requestsBefore := env.fake.requests
	env.fake.mu.Unlock()

	second, err := Run(ctx, env.conn, makeOptions(false))
	require.NoError(t, err)
	require.Zero(t, second.CopiedSessions)
	require.Zero(t, second.CopiedMessages)
	require.Zero(t, second.CopiedRuns)
	require.Zero(t, second.CopiedNotes)
	require.Zero(t, second.SessionsToCopy)
	require.Zero(t, second.MessagesToCopy)
	require.Zero(t, second.TurnsToCopy)
	require.Zero(t, second.NotesToCopy)
	require.Equal(t, 1, second.SessionsAlready)
	require.Equal(t, 2, second.MessagesAlready)
	require.Equal(t, 1, second.TurnsAlready)
	require.Equal(t, 1, second.NotesAlready)

	env.fake.mu.Lock()
	require.Equal(t, requestsBefore, env.fake.requests, "a second run sends no request")
	require.Len(t, env.fake.threads, 1, "no duplicate thread")
	require.Len(t, env.fake.events[threadID], 2, "no duplicate message")
	require.Len(t, env.fake.runs, 1, "no duplicate run")
	require.Len(t, env.fake.notes, 1, "no duplicate note")
	env.fake.mu.Unlock()
}

// TestBackfillReusesLiveThread checks a session that already has an
// account thread from the live recorder: backfill appends only the missing
// message and does not duplicate the thread or the message already there.
func TestBackfillReusesLiveThread(t *testing.T) {
	env, makeOptions := openBackfillEnv(t)
	ctx := env.ctx

	sessions, err := env.sessSvc.List(ctx)
	require.NoError(t, err)
	messages, err := env.msgSvc.List(ctx, sessions[0].ID)
	require.NoError(t, err)
	require.Len(t, messages, 2)

	recorder := threads.NewRecorderWithConn(env.dataDir, env.projectDir, "test-box", env.conn)
	projectKey := threadProjectKey(memory.ResolveIdentity(env.projectDir).ProjectKey, env.projectDir)
	recorder.UseClient(env.threads, projectKey)
	require.NoError(t, recorder.Append(ctx, sessions[0].ID, threads.EventKindMessage, threads.MessagePayload(messages[0])))
	liveThread := recorder.ThreadID(ctx, sessions[0].ID)
	require.NotEmpty(t, liveThread)

	result, err := Run(ctx, env.conn, makeOptions(false))
	require.NoError(t, err)
	require.Zero(t, result.CopiedSessions, "the existing thread is reused")
	require.Equal(t, 1, result.CopiedMessages, "only the missing message is appended")
	require.Equal(t, 1, result.CopiedRuns)

	env.fake.mu.Lock()
	require.Len(t, env.fake.threads, 1)
	require.Len(t, env.fake.events[liveThread], 2)
	env.fake.mu.Unlock()

	// A second backfill still sends nothing.
	env.fake.mu.Lock()
	before := env.fake.requests
	env.fake.mu.Unlock()
	again, err := Run(ctx, env.conn, makeOptions(false))
	require.NoError(t, err)
	require.Zero(t, again.CopiedSessions)
	require.Zero(t, again.CopiedMessages)
	require.Zero(t, again.CopiedRuns)
	env.fake.mu.Lock()
	require.Equal(t, before, env.fake.requests)
	env.fake.mu.Unlock()
}
