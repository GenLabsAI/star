package workspace

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"strings"
	"time"

	"github.com/charmbracelet/crush/internal/cloud"
	"github.com/charmbracelet/crush/internal/message"
	"github.com/charmbracelet/crush/internal/session"
	"github.com/charmbracelet/crush/internal/threads"
)

// Cloud threads opened from the account hub (issue #48) are driven through
// the hub's thread routes and SSE stream inside the normal chat view. The
// account thread is the transcript; the local session is the view onto
// it, with recording suspended because the hub owns the record.

func (w *AppWorkspace) hubClient() *cloud.Client {
	token := strings.TrimSpace(os.Getenv("DECA_API_KEY"))
	if token == "" && cloud.SessionCredential() == "" {
		return nil
	}
	return cloud.NewClient(cloud.APIBaseURL(), token, "")
}

// localThreadDeviceID returns this machine's device id when threadID is a
// local thread this machine owns.
func (w *AppWorkspace) localThreadDeviceID(threadID string) string {
	if w == nil || w.app == nil || w.app.Threads == nil || threadID == "" {
		return ""
	}
	return w.app.Threads.LocalThreadDeviceID(threadID)
}

// LocalDeviceID returns the id this machine uses for its local runs. The
// UI compares it with the run's device id so a local run shows read-only
// everywhere except on the machine that started it (GenLabsAI/star#52).
func (w *AppWorkspace) LocalDeviceID() string {
	if w == nil || w.app == nil || w.app.Threads == nil {
		return ""
	}
	return w.app.Threads.DeviceID()
}

// hubControlClient returns the hub client for control calls. It always
// carries this machine's device id: the account ignores it for cloud runs
// and uses it to allow control of this machine's local runs. A local run
// started on another device keeps refusing control with 403.
func (w *AppWorkspace) hubControlClient(threadID string) *cloud.Client {
	client := w.hubClient()
	if client == nil {
		return nil
	}
	if id := w.LocalDeviceID(); id != "" {
		return client.WithDeviceID(id)
	}
	return client
}

// OpenCloudThread opens an account thread by id in a local session bound
// to it, imports the whole transcript from the thread records, and marks
// the session as a cloud session. It does not start the old relay
// re-attach: hub mode streams the thread's live state and ACP frames.
func (w *AppWorkspace) OpenCloudThread(ctx context.Context, threadID, title string) (session.Session, error) {
	if w == nil || w.app == nil || w.app.Threads == nil {
		return session.Session{}, errors.New("Cloud threads need a local workspace")
	}
	if !w.app.Threads.SignedIn() {
		return session.Session{}, errors.New("Cloud threads need a sign-in: run `star login`, or set DECA_API_KEY")
	}
	if strings.TrimSpace(threadID) == "" {
		return session.Session{}, errors.New("A cloud thread id is required")
	}
	sessionID := w.app.Threads.SessionForThread(threadID)
	if sessionID == "" {
		name := strings.TrimSpace(title)
		if name == "" {
			name = "Cloud thread"
		}
		sess, err := w.app.CreateSession(ctx, name)
		if err != nil {
			return session.Session{}, fmt.Errorf("Failed to open the cloud thread: %w", err)
		}
		if err := w.app.Threads.BindThread(sess.ID, threadID, "cloud"); err != nil {
			return session.Session{}, fmt.Errorf("Failed to record where the cloud thread lives: %w", err)
		}
		sessionID = sess.ID
	}
	// The hub records this thread's events; a client-local append would
	// duplicate them.
	w.app.Threads.SuspendRecording(sessionID)
	if w.app.SessionRuntime != nil {
		if err := w.app.SessionRuntime.SetCloudSession(ctx, sessionID, ""); err != nil {
			return session.Session{}, fmt.Errorf("Failed to record cloud mode: %w", err)
		}
	}
	if _, err := w.app.Threads.ImportThread(ctx, threads.Raw(w.app.Messages), sessionID, threadID); err != nil {
		return session.Session{}, err
	}
	return w.app.Sessions.Get(ctx, sessionID)
}

// CloudThreadID returns the account thread a session points at, or empty.
func (w *AppWorkspace) CloudThreadID(sessionID string) string {
	if w == nil || w.app == nil || w.app.Threads == nil || sessionID == "" {
		return ""
	}
	return w.app.Threads.ThreadIDFor(sessionID)
}

// CloudThreadState reads one thread's live state from the hub. A cloud run
// that never attached, never sent a heartbeat and is older than two lease
// windows is dead. The backend sweep only handles runs with a lease, so
// star settles it with the existing run patch and re-reads the state.
func (w *AppWorkspace) CloudThreadState(ctx context.Context, threadID string) (cloud.HubState, error) {
	client := w.hubClient()
	if client == nil {
		return cloud.HubState{}, errors.New("Cloud threads need a GenLabs sign-in: run `star login`, or set DECA_API_KEY")
	}
	state, err := client.HubThreadState(ctx, threadID)
	if err != nil {
		return state, err
	}
	if !hubCloudRunLooksDead(state, time.Now()) {
		return state, nil
	}
	account := threads.NewClient(cloud.APIBaseURL(), cloud.SessionCredential(), strings.TrimSpace(os.Getenv("DECA_API_KEY")))
	if _, serr := threads.SweepStaleRuns(ctx, account, "", threads.DefaultLeaseTTL, time.Now()); serr != nil {
		return state, nil
	}
	if fresh, ferr := client.HubThreadState(ctx, threadID); ferr == nil {
		return fresh, nil
	}
	return state, nil
}

// hubCloudRunLooksDead reports whether a hub state describes a cloud run
// that started but never became live or attached after two lease windows.
func hubCloudRunLooksDead(state cloud.HubState, now time.Time) bool {
	if state.Live || state.Attached || state.Run == nil {
		return false
	}
	name := strings.ToLower(strings.TrimSpace(state.State))
	if name == "" || name == "unknown" {
		name = strings.ToLower(strings.TrimSpace(fmt.Sprint(state.RunState)))
	}
	if name == "" {
		name = strings.ToLower(strings.TrimSpace(state.Run.State))
	}
	switch name {
	case "starting", "created", "running", "queued", "stopping", "in_progress":
	default:
		return false
	}
	started, ok := parseHubTime(state.Run.StartedAt)
	if !ok {
		return false
	}
	return now.Sub(started) > 2*threads.DefaultLeaseTTL
}

func parseHubTime(value string) (time.Time, bool) {
	value = strings.TrimSpace(value)
	if value == "" {
		return time.Time{}, false
	}
	for _, layout := range []string{time.RFC3339Nano, time.RFC3339, "2006-01-02T15:04:05.999999"} {
		if t, err := time.Parse(layout, value); err == nil {
			return t, true
		}
	}
	return time.Time{}, false
}

// CloudThreadPrompt sends a prompt through the hub, which queues it behind
// an active run and attributes it to this account. On success the prompt
// is echoed into the local transcript right away, so the chat shows it
// while it waits or runs; the hub's own message event dedupes later.
func (w *AppWorkspace) CloudThreadPrompt(ctx context.Context, sessionID, threadID, prompt string) (cloud.HubActionResult, error) {
	client := w.hubControlClient(threadID)
	if client == nil {
		return cloud.HubActionResult{}, errors.New("Cloud threads need a GenLabs sign-in: run `star login`, or set DECA_API_KEY")
	}
	res, err := client.HubPrompt(ctx, threadID, prompt)
	if err != nil {
		return res, err
	}
	if w.app != nil && w.app.Messages != nil && sessionID != "" {
		if _, err := threads.Raw(w.app.Messages).Create(ctx, sessionID, message.CreateMessageParams{
			Role:  message.User,
			Parts: []message.ContentPart{message.TextContent{Text: prompt}},
		}); err != nil {
			return res, fmt.Errorf("Prompt was sent, but the local echo failed: %w", err)
		}
	}
	return res, nil
}

// CloudThreadAnswer answers the pending question through the hub.
func (w *AppWorkspace) CloudThreadAnswer(ctx context.Context, threadID, runID string, payload map[string]any) (cloud.HubActionResult, error) {
	client := w.hubControlClient(threadID)
	if client == nil {
		return cloud.HubActionResult{}, errors.New("Cloud threads need a GenLabs sign-in: run `star login`, or set DECA_API_KEY")
	}
	return client.HubAnswer(ctx, threadID, runID, payload)
}

// CloudThreadCancel asks the hub to stop the thread's active run.
func (w *AppWorkspace) CloudThreadCancel(ctx context.Context, threadID string) (cloud.HubActionResult, error) {
	client := w.hubControlClient(threadID)
	if client == nil {
		return cloud.HubActionResult{}, errors.New("Cloud threads need a GenLabs sign-in: run `star login`, or set DECA_API_KEY")
	}
	return client.HubCancel(ctx, threadID)
}

// CloudThreadSync imports any new account events into the local session.
func (w *AppWorkspace) CloudThreadSync(ctx context.Context, sessionID, threadID string) (int, error) {
	if w == nil || w.app == nil || w.app.Threads == nil {
		return 0, nil
	}
	return w.app.Threads.ImportThread(ctx, threads.Raw(w.app.Messages), sessionID, threadID)
}

// CloudThreadApplyFrame translates one hub ACP frame into local messages.
func (w *AppWorkspace) CloudThreadApplyFrame(ctx context.Context, sessionID string, data json.RawMessage) (bool, error) {
	if w == nil || w.app == nil || w.app.Messages == nil || sessionID == "" {
		return false, nil
	}
	// If a local relay cloud turn is still streaming this session's run,
	// it already writes the ACP updates into the transcript. Applying the
	// hub's copy of the same run would duplicate every message.
	w.cloudMu.Lock()
	_, relayActive := w.cloudRuns[sessionID]
	w.cloudMu.Unlock()
	if relayActive {
		return false, nil
	}
	w.hubMu.Lock()
	if w.hubTurns == nil {
		w.hubTurns = make(map[string]*cloud.HubACPTurn)
	}
	turn := w.hubTurns[sessionID]
	if turn == nil {
		model, provider := "", ""
		if m := w.AgentSessionModel(sessionID); m.ModelCfg.Model != "" {
			model, provider = m.ModelCfg.Model, string(m.ModelCfg.Provider)
		}
		if model == "" && w.app.Threads != nil {
			// A cloud thread has no local model; the account run names
			// the model that serves it until a frame carries one.
			if threadID := w.app.Threads.ThreadIDFor(sessionID); threadID != "" {
				if work, _, err := w.app.Threads.ActiveRun(ctx, threadID); err == nil {
					model = work.Model
				}
			}
		}
		turn = cloud.NewHubACPTurn(threads.Raw(w.app.Messages), sessionID, model, provider)
		w.hubTurns[sessionID] = turn
	}
	w.hubMu.Unlock()
	done, err := turn.ApplyFrame(data)
	if err != nil {
		return done, err
	}
	if done {
		w.CloudThreadFinish(sessionID, "done", "")
	}
	return done, nil
}

// CloudThreadFinish closes the open assistant message for a hub run with
// the state the hub reported.
func (w *AppWorkspace) CloudThreadFinish(sessionID, state, errText string) {
	if w == nil || sessionID == "" {
		return
	}
	w.hubMu.Lock()
	turn := w.hubTurns[sessionID]
	w.hubMu.Unlock()
	if turn == nil {
		return
	}
	switch strings.ToLower(strings.TrimSpace(state)) {
	case threads.RunFailed, "error":
		turn.Finish(message.FinishReasonError, errText)
	case threads.RunStopped, "cancelled", "canceled":
		turn.Finish(message.FinishReasonCanceled, "Stopped on the hub")
	default:
		turn.Finish(message.FinishReasonEndTurn, "")
	}
}

// CloudThreadSnapshot reads one thread with its newest events from the
// account API, including action events for attribution.
func (w *AppWorkspace) CloudThreadSnapshot(ctx context.Context, threadID string, events int) (threads.Snapshot, error) {
	client := threads.NewClient(cloud.APIBaseURL(), cloud.SessionCredential(), strings.TrimSpace(os.Getenv("DECA_API_KEY")))
	return client.GetThread(ctx, threadID, events)
}

// CloudThreadStream opens the hub's SSE stream for a thread (or run).
func (w *AppWorkspace) CloudThreadStream(threadID, runID string) *cloud.HubStream {
	client := w.hubClient()
	if client == nil || threadID == "" {
		return nil
	}
	return client.NewHubStream(threadID, runID)
}
