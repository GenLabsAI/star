package threads

// The recorder is where a conversation becomes an account record.
//
// One session is one thread. The first append creates the thread with the
// project key this workspace resolves to (github.com/owner/name), and the
// laptop keeps a small cursor file naming that thread, so a reload finds
// the same record instead of making a second one. Signed out there is no
// cursor and no network call: the session store stays the whole answer,
// exactly as before.
//
// Events are appended as each message is created or finished, not at the
// end of the turn. A stale sequence is a 409 that names the newest
// sequence and writes nothing, so the batch is renumbered at it and sent
// once more. That is the only retry, and it cannot duplicate an event.

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"github.com/charmbracelet/crush/internal/cloud"
	"github.com/charmbracelet/crush/internal/message"
)

const (
	// indexDirName is the folder beside the session store that holds one
	// cursor file per session.
	indexDirName = "threads"
	// appendTimeout bounds one append, so a slow network never holds a
	// turn open.
	appendTimeout = 8 * time.Second
	// queueDepth bounds what one session may queue while the network is
	// slow. A full queue blocks the producer instead of dropping an
	// event, because a dropped event is lost from the transcript.
	queueDepth = 1024
	// transcriptWindow is the newest events a reload asks for. It is the
	// API's maximum window.
	transcriptWindow = 500
	// maxPayloadBytes keeps one event under the API's 256 KiB limit,
	// with room for the JSON envelope.
	maxPayloadBytes = 200 * 1024
)

// ErrNoProjectKey is reported when a signed-in user works in a folder
// with no git remote. There is no honest project key then, so the
// transcript stays local. It is never shown as a turn error.
var ErrNoProjectKey = errors.New("this folder has no git remote, so its threads are not saved to your account")

// Recorder keeps the account thread for each session and appends to it.
type Recorder struct {
	mu         sync.Mutex
	client     *Client
	projectKey string
	projectDir string
	dataDir    string
	machine    string
	signedIn   bool
	attachErr  error
	sessions   map[string]*sessionThread

	// suspended marks sessions whose transcript the cloud records itself,
	// so this client does not append duplicate events.
	suspended map[string]bool
}

// sessionThread is the cursor and in-flight work for one session.
type sessionThread struct {
	mu       sync.Mutex
	id       string
	threadID string
	source   string
	lastSeq  int64
	pending  []OutgoingEvent
	run      *activeRun
	queue    chan queueItem
	once     sync.Once
}

type activeRun struct {
	id    string
	state string
	// finished marks a run that reached done, failed or stopped. The next
	// prompt starts a new run in the same thread.
	finished bool
}

type queueItem struct {
	kind    string
	payload map[string]any
	done    chan error
}

// index is the cursor file: which account thread this session is, and the
// newest sequence written here.
type index struct {
	ThreadID     string `json:"thread_id"`
	ProjectKey   string `json:"project_key,omitempty"`
	Source       string `json:"source,omitempty"`
	LastSequence int64  `json:"last_sequence"`
}

// NewRecorder builds a recorder for one workspace. Attach resolves the
// credential and the project key.
func NewRecorder(dataDir, projectDir, machine string) *Recorder {
	return &Recorder{
		dataDir:    dataDir,
		projectDir: projectDir,
		machine:    machine,
		sessions:   map[string]*sessionThread{},
	}
}

// Attach reuses the sign-in the memory client already resolves: the
// sessionid cookie saved by `star login`, or a Bearer DECA key. Signed
// out is not an error. Signed in without a git remote leaves the recorder
// unsigned for the account and reports ErrNoProjectKey once.
func (r *Recorder) Attach(ctx context.Context) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.client = nil
	r.signedIn = false
	r.attachErr = nil

	sessionID := cloud.SessionCredential()
	apiKey := strings.TrimSpace(os.Getenv("DECA_API_KEY"))
	if sessionID == "" && apiKey == "" {
		return nil
	}
	key := ""
	if r.projectDir != "" {
		if repo, ok := cloud.DetectRepo(ctx, r.projectDir); ok {
			key = repo.ProjectKey()
		}
	}
	if key == "" {
		r.attachErr = ErrNoProjectKey
		return ErrNoProjectKey
	}
	r.projectKey = key
	r.client = NewClient(cloud.APIBaseURL(), sessionID, apiKey)
	r.signedIn = true
	return nil
}

// SignedIn reports whether threads are written to the account.
func (r *Recorder) SignedIn() bool {
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.signedIn
}

// ProjectKey is the account key for this workspace, e.g.
// github.com/genlabsai/star. Empty when the folder has no git remote.
func (r *Recorder) ProjectKey() string {
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.projectKey
}

// Machine is the name a run records.
func (r *Recorder) Machine() string { return r.machine }

// UseClient installs a client directly, for tests and for the real-API
// run. It marks the recorder signed in.
func (r *Recorder) UseClient(client *Client, projectKey string) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.client = client
	r.projectKey = projectKey
	r.signedIn = client != nil
}

// state returns the per-session state, making it on first use.
func (r *Recorder) state(sessionID string) *sessionThread {
	r.mu.Lock()
	defer r.mu.Unlock()
	st, ok := r.sessions[sessionID]
	if !ok {
		st = &sessionThread{id: sessionID, source: "local"}
		r.sessions[sessionID] = st
	}
	return st
}

func (r *Recorder) accountClient() (*Client, bool) {
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.client, r.signedIn && r.client != nil
}

func (r *Recorder) indexPath(sessionID string) (string, error) {
	if r.dataDir == "" {
		return "", errors.New("no data directory for thread cursors")
	}
	name := filepath.Base(sessionID)
	if name == "" || name == "." || name == string(filepath.Separator) {
		return "", fmt.Errorf("session %q has no usable name", sessionID)
	}
	return filepath.Join(r.dataDir, indexDirName, name+".json"), nil
}

func (r *Recorder) readIndex(sessionID string) (index, bool) {
	path, err := r.indexPath(sessionID)
	if err != nil {
		return index{}, false
	}
	data, err := os.ReadFile(path)
	if err != nil {
		return index{}, false
	}
	var stored index
	if err := json.Unmarshal(data, &stored); err != nil || stored.ThreadID == "" {
		return index{}, false
	}
	return stored, true
}

func (r *Recorder) writeIndex(sessionID string, stored index) error {
	path, err := r.indexPath(sessionID)
	if err != nil {
		return err
	}
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return fmt.Errorf("Failed to create the thread folder: %w", err)
	}
	data, err := json.MarshalIndent(stored, "", "  ")
	if err != nil {
		return fmt.Errorf("Failed to encode the thread cursor: %w", err)
	}
	data = append(data, '\n')
	tmp := path + ".tmp"
	if err := os.WriteFile(tmp, data, 0o644); err != nil {
		return fmt.Errorf("Failed to write the thread cursor: %w", err)
	}
	if err := os.Rename(tmp, path); err != nil {
		_ = os.Remove(tmp)
		return fmt.Errorf("Failed to save the thread cursor: %w", err)
	}
	return nil
}

func (r *Recorder) eraseIndex(sessionID string) {
	if path, err := r.indexPath(sessionID); err == nil {
		_ = os.Remove(path)
	}
}

// ensureThread resolves the account thread for a session, creating it on
// first use. Signed out it reports false and touches nothing.
func (r *Recorder) ensureThread(ctx context.Context, st *sessionThread) (bool, error) {
	if _, ok := r.accountClient(); !ok {
		return false, nil
	}
	if st.threadID != "" {
		return true, nil
	}
	if stored, ok := r.readIndex(st.id); ok {
		st.threadID = stored.ThreadID
		st.lastSeq = stored.LastSequence
		if stored.Source != "" {
			st.source = stored.Source
		}
		return true, nil
	}
	client, _ := r.accountClient()
	thread, err := client.CreateThread(ctx, r.ProjectKey(), st.source, "")
	if err != nil {
		return false, err
	}
	st.threadID = thread.ID
	if thread.Source != "" {
		st.source = thread.Source
	}
	if err := r.writeIndex(st.id, index{
		ThreadID:   thread.ID,
		ProjectKey: thread.ProjectKey,
		Source:     st.source,
	}); err != nil {
		slog.Warn("Failed to record the thread cursor", "session", st.id, "error", err)
	}
	return true, nil
}

// Append writes one event to the session's thread as it happens. Signed
// out it is a no-op, so nothing new is required of the user.
func (r *Recorder) Append(ctx context.Context, sessionID, kind string, payload map[string]any) error {
	st := r.state(sessionID)
	st.mu.Lock()
	defer st.mu.Unlock()
	return r.appendLocked(ctx, st, kind, payload)
}

// appendLocked queues the event and flushes the queue in order. A failed
// flush keeps the event for the next attempt, so an event is neither
// dropped nor sent twice.
func (r *Recorder) appendLocked(ctx context.Context, st *sessionThread, kind string, payload map[string]any) error {
	if _, ok := r.accountClient(); !ok {
		return nil
	}
	if len(payload) > 0 {
		payload = fitPayload(payload)
	}
	st.pending = append(st.pending, OutgoingEvent{Kind: kind, Payload: payload})
	return r.flushLocked(ctx, st)
}

// flushLocked sends everything pending. Sequences are assigned at send
// time from the cursor, so a queued event never carries a stale number
// into a second attempt.
func (r *Recorder) flushLocked(ctx context.Context, st *sessionThread) error {
	if len(st.pending) == 0 {
		return nil
	}
	ok, err := r.ensureThread(ctx, st)
	if err != nil || !ok {
		return err
	}
	client, _ := r.accountClient()

	attempts := 0
	for {
		attempts++
		batch := make([]OutgoingEvent, len(st.pending))
		for i, event := range st.pending {
			event.Sequence = st.lastSeq + int64(i) + 1
			batch[i] = event
		}
		callCtx, cancel := context.WithTimeout(ctx, appendTimeout)
		result, err := client.AppendEvents(callCtx, st.threadID, batch)
		cancel()
		if err == nil {
			st.lastSeq = result.LastSequence
			st.pending = nil
			_ = r.writeIndex(st.id, index{
				ThreadID:     st.threadID,
				ProjectKey:   r.ProjectKey(),
				Source:       st.source,
				LastSequence: st.lastSeq,
			})
			return nil
		}
		var stale *StaleError
		if !errors.As(err, &stale) {
			// Keep the events queued; the next append retries them.
			return err
		}
		// The server names the newest sequence and wrote nothing, so the
		// same events are renumbered at it and sent once more.
		st.lastSeq = stale.LastSequence
		if attempts >= 2 {
			return err
		}
	}
}

// AppendAsync queues an event and returns at once, so no UI action waits
// on the network. Appends for one session are sent in the order they were
// queued. Flush waits for the queue to drain.
func (r *Recorder) AppendAsync(sessionID, kind string, payload map[string]any) {
	if _, ok := r.accountClient(); !ok {
		return
	}
	st := r.state(sessionID)
	st.once.Do(func() {
		st.queue = make(chan queueItem, queueDepth)
		go r.worker(st)
	})
	st.queue <- queueItem{kind: kind, payload: payload}
}

// Flush waits until every async append for the session has been sent. It
// is meant for shutdown and tests, not for a turn path.
func (r *Recorder) Flush(ctx context.Context, sessionID string) error {
	if _, ok := r.accountClient(); !ok {
		return nil
	}
	st := r.state(sessionID)
	done := make(chan error, 1)
	st.queue <- queueItem{done: done}
	select {
	case err := <-done:
		return err
	case <-ctx.Done():
		return ctx.Err()
	}
}

func (r *Recorder) worker(st *sessionThread) {
	for item := range st.queue {
		if item.done != nil {
			item.done <- r.drain(st)
			continue
		}
		st.mu.Lock()
		err := r.appendLocked(context.Background(), st, item.kind, item.payload)
		st.mu.Unlock()
		if err != nil {
			slog.Warn("Thread event stayed queued", "session", st.id, "kind", item.kind, "error", err)
		}
	}
}

func (r *Recorder) drain(st *sessionThread) error {
	st.mu.Lock()
	defer st.mu.Unlock()
	return r.flushLocked(context.Background(), st)
}

// AppendMessage writes one message as an event. The payload is what a
// reload needs to rebuild the transcript: role, text, and the shape of
// each tool call and result. Binary attachments stay on the machine.
func (r *Recorder) AppendMessage(ctx context.Context, msg message.Message) error {
	return r.Append(ctx, msg.SessionID, EventKindMessage, MessagePayload(msg))
}

// MessagePayload turns a message into the event payload.
func MessagePayload(msg message.Message) map[string]any {
	return map[string]any{
		"message_id": msg.ID,
		"role":       string(msg.Role),
		"model":      msg.Model,
		"provider":   msg.Provider,
		"created_at": msg.CreatedAt,
		"parts":      PartsPayload(msg),
	}
}

// PartsPayload keeps the parts that describe the conversation and drops
// binary data, which the event limit cannot carry.
func PartsPayload(msg message.Message) []map[string]any {
	parts := make([]map[string]any, 0, len(msg.Parts))
	for _, part := range msg.Parts {
		switch p := part.(type) {
		case message.TextContent:
			parts = append(parts, map[string]any{"type": "text", "text": p.Text})
		case message.ReasoningContent:
			parts = append(parts, map[string]any{"type": "reasoning", "text": p.Thinking})
		case message.ToolCall:
			parts = append(parts, map[string]any{
				"type":  "tool_call",
				"id":    p.ID,
				"name":  p.Name,
				"input": truncate(p.Input, 8*1024),
			})
		case message.ToolResult:
			parts = append(parts, map[string]any{
				"type":         "tool_result",
				"tool_call_id": p.ToolCallID,
				"name":         p.Name,
				"content":      truncate(p.Content, 32*1024),
				"is_error":     p.IsError,
			})
		case message.ShellCommand:
			parts = append(parts, map[string]any{
				"type":      "shell_command",
				"command":   p.Command,
				"output":    truncate(p.Output, 32*1024),
				"exit_code": p.ExitCode,
			})
		case message.SubAgentReport:
			parts = append(parts, map[string]any{
				"type":   "subagent_report",
				"label":  p.Label,
				"output": truncate(p.Output, 32*1024),
				"failed": p.Failed,
			})
		}
	}
	return parts
}

// fitPayload trims the longest text part until the payload fits the
// event limit. A trimmed payload is still a readable transcript; a
// refused one would lose the event.
func fitPayload(payload map[string]any) map[string]any {
	data, err := json.Marshal(payload)
	if err != nil || len(data) <= maxPayloadBytes {
		return payload
	}
	parts, _ := payload["parts"].([]map[string]any)
	for i := range parts {
		text, ok := parts[i]["text"].(string)
		if !ok {
			text, _ = parts[i]["content"].(string)
		}
		if text != "" {
			parts[i]["text"] = truncate(text, len(text)/2)
			parts[i]["content"] = truncate(text, len(text)/2)
		}
	}
	data, err = json.Marshal(payload)
	if err == nil && len(data) <= maxPayloadBytes {
		return payload
	}
	limit := len(parts) - 1
	for limit > 1 {
		trimmed := append([]map[string]any{}, parts[:limit]...)
		payload["parts"] = trimmed
		data, err = json.Marshal(payload)
		if err == nil && len(data) <= maxPayloadBytes {
			return payload
		}
		limit--
	}
	return payload
}

func truncate(text string, limit int) string {
	if limit <= 0 || len(text) <= limit {
		return text
	}
	return text[:limit] + "\n[truncated]"
}

// Entry is one event read back from the account.
type Entry struct {
	Sequence  int64            `json:"sequence"`
	Kind      string           `json:"kind"`
	MessageID string           `json:"message_id,omitempty"`
	Role      string           `json:"role,omitempty"`
	Parts     []map[string]any `json:"parts,omitempty"`
	CreatedAt string           `json:"created_at,omitempty"`
}

// Text joins the text parts of an entry, for a rebuild and for tests.
func (e Entry) Text() string {
	var sb strings.Builder
	for _, part := range e.Parts {
		if text, ok := part["text"].(string); ok {
			if sb.Len() > 0 {
				sb.WriteString("\n")
			}
			sb.WriteString(text)
		}
	}
	return sb.String()
}

// Transcript rebuilds the conversation from the thread's events. Events
// are append-only, so a message that was appended twice (created, then
// finished) keeps its first position and its newest content.
func (r *Recorder) Transcript(ctx context.Context, sessionID string, limit int) ([]Entry, error) {
	client, ok := r.accountClient()
	if !ok {
		return nil, nil
	}
	if limit <= 0 || limit > transcriptWindow {
		limit = transcriptWindow
	}
	st := r.state(sessionID)
	st.mu.Lock()
	_, err := r.ensureThread(ctx, st)
	threadID := st.threadID
	st.mu.Unlock()
	if err != nil {
		return nil, err
	}
	if threadID == "" {
		return nil, nil
	}
	snapshot, err := client.GetThread(ctx, threadID, limit)
	if err != nil {
		return nil, err
	}

	var entries []Entry
	positions := map[string]int{}
	for _, event := range snapshot.Events {
		var payload struct {
			MessageID string           `json:"message_id"`
			Role      string           `json:"role"`
			Parts     []map[string]any `json:"parts"`
		}
		if err := json.Unmarshal(event.Payload, &payload); err != nil {
			continue
		}
		entry := Entry{
			Sequence:  event.Sequence,
			Kind:      event.Kind,
			MessageID: payload.MessageID,
			Role:      payload.Role,
			Parts:     payload.Parts,
			CreatedAt: event.CreatedAt,
		}
		if payload.MessageID != "" {
			if at, seen := positions[payload.MessageID]; seen {
				entries[at].Parts = entry.Parts
				continue
			}
			positions[payload.MessageID] = len(entries)
		}
		entries = append(entries, entry)
	}

	st.mu.Lock()
	if len(st.pending) == 0 && snapshot.LastSequence > st.lastSeq {
		st.lastSeq = snapshot.LastSequence
		_ = r.writeIndex(st.id, index{
			ThreadID:     st.threadID,
			ProjectKey:   r.ProjectKey(),
			Source:       st.source,
			LastSequence: st.lastSeq,
		})
	}
	st.mu.Unlock()
	return entries, nil
}

// Forget removes the local cursor for a session. The account thread is
// never deleted: its events are append-only.
func (r *Recorder) Forget(sessionID string) {
	r.eraseIndex(sessionID)
}

// TurnStarted records a run when a turn starts, in the session's thread.
func (r *Recorder) TurnStarted(ctx context.Context, sessionID, model string) {
	if _, ok := r.accountClient(); !ok {
		return
	}
	st := r.state(sessionID)
	st.mu.Lock()
	defer st.mu.Unlock()
	if st.run != nil && !st.run.finished {
		return
	}
	callCtx, cancel := context.WithTimeout(ctx, appendTimeout)
	defer cancel()
	r.startRunLocked(callCtx, st, st.source, model)
}

// SuspendRecording stops this client from appending a session's messages
// to its account thread. A detached cloud turn is recorded on the server,
// so the client only renders the stream and does not duplicate events.
func (r *Recorder) SuspendRecording(sessionID string) {
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.suspended == nil {
		r.suspended = map[string]bool{}
	}
	r.suspended[sessionID] = true
}

// ResumeRecording lets this client record the session's messages again.
func (r *Recorder) ResumeRecording(sessionID string) {
	r.mu.Lock()
	defer r.mu.Unlock()
	delete(r.suspended, sessionID)
}

// RecordingSuspended reports whether the cloud owns this session's record.
func (r *Recorder) RecordingSuspended(sessionID string) bool {
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.suspended[sessionID]
}

// StartCloudRun prepares a cloud turn: the thread exists (source cloud),
// a run is created, and its id and minted deca_run_ token are returned for
// the cloud machine. It returns empty strings when unsigned.
func (r *Recorder) StartCloudRun(ctx context.Context, sessionID, model string) (threadID, runID, token string) {
	if _, ok := r.accountClient(); !ok {
		return "", "", ""
	}
	st := r.state(sessionID)
	st.mu.Lock()
	defer st.mu.Unlock()
	st.source = "cloud"
	return r.startRunLocked(ctx, st, "cloud", model)
}

func (r *Recorder) startRunLocked(ctx context.Context, st *sessionThread, source, model string) (string, string, string) {
	if st.run != nil && !st.run.finished {
		return st.threadID, st.run.id, ""
	}
	ok, err := r.ensureThread(ctx, st)
	if err != nil || !ok || st.threadID == "" {
		if err != nil {
			slog.Warn("No account run for this turn", "session", st.id, "error", err)
		}
		return "", "", ""
	}
	client, _ := r.accountClient()
	minted, err := client.CreateRun(ctx, st.threadID, r.machine, model)
	if err != nil {
		slog.Warn("No account run for this turn", "session", st.id, "error", err)
		return "", "", ""
	}
	st.run = &activeRun{id: minted.Run.ID, state: minted.Run.State}
	r.setRunStateLocked(ctx, st, RunRunning)
	return st.threadID, minted.Run.ID, minted.RunToken
}

// RunWaiting records that the agent waits on a human. A run with no
// account record is left alone.
func (r *Recorder) RunWaiting(ctx context.Context, sessionID string) {
	r.setState(ctx, sessionID, RunWaiting)
}

// RunRunning records that the agent is working again after a wait.
func (r *Recorder) RunRunning(ctx context.Context, sessionID string) {
	r.setState(ctx, sessionID, RunRunning)
}

// FinishAccountRun records the end of a run this process did not create,
// e.g. a cloud turn re-attached after the app was reopened. The run id is
// the account's, so the record is settled the same way a local turn
// settles its own.
func (r *Recorder) FinishAccountRun(ctx context.Context, runID, state string) error {
	if runID == "" {
		return nil
	}
	client, ok := r.accountClient()
	if !ok {
		return nil
	}
	if _, err := client.PatchRun(ctx, runID, state); err != nil {
		return fmt.Errorf("Failed to record the cloud run's end: %w", err)
	}
	return nil
}

// FinishRun records the end of a turn: done on success, stopped when the
// user cancelled it and failed on an error.
func (r *Recorder) FinishRun(ctx context.Context, sessionID, errText string, cancelled bool) {
	state := RunDone
	switch {
	case errText != "" && cancelled:
		state = RunStopped
	case errText != "":
		state = RunFailed
	case cancelled:
		state = RunStopped
	}
	r.setState(ctx, sessionID, state)
}

func (r *Recorder) setState(ctx context.Context, sessionID, state string) {
	if _, ok := r.accountClient(); !ok {
		return
	}
	st := r.state(sessionID)
	st.mu.Lock()
	defer st.mu.Unlock()
	r.setRunStateLocked(ctx, st, state)
}

func (r *Recorder) setRunStateLocked(ctx context.Context, st *sessionThread, state string) {
	if st.run == nil || st.run.state == state {
		return
	}
	client, _ := r.accountClient()
	run, err := client.PatchRun(ctx, st.run.id, state)
	if err != nil {
		slog.Warn("Failed to record the run state", "session", st.id, "state", state, "error", err)
		return
	}
	st.run.state = run.State
	switch run.State {
	case RunDone, RunFailed, RunStopped:
		st.run.finished = true
	}
}

// Runs lists this account's runs, so a later screen can show them. Data
// only: no UI is built here.
func (r *Recorder) Runs(ctx context.Context, state, machine string) ([]Run, error) {
	client, ok := r.accountClient()
	if !ok {
		return nil, nil
	}
	return client.ListRuns(ctx, state, machine)
}

// RunID returns the run the session's current turn owns, for logs and
// tests. Empty when the turn has no account record.
func (r *Recorder) RunID(sessionID string) string {
	st := r.state(sessionID)
	st.mu.Lock()
	defer st.mu.Unlock()
	if st.run == nil {
		return ""
	}
	return st.run.id
}

// RunState returns the last state written for the session's run.
// RunState returns the state this process recorded for a session's run.
func (r *Recorder) RunState(sessionID string) string {
	st := r.state(sessionID)
	st.mu.Lock()
	defer st.mu.Unlock()
	if st.run == nil {
		return ""
	}
	return st.run.state
}

// ThreadID returns the account thread of the session, creating it when
// the caller is signed in. Empty when unsigned.
func (r *Recorder) ThreadID(ctx context.Context, sessionID string) string {
	if _, ok := r.accountClient(); !ok {
		return ""
	}
	st := r.state(sessionID)
	st.mu.Lock()
	defer st.mu.Unlock()
	if _, err := r.ensureThread(ctx, st); err != nil {
		return ""
	}
	return st.threadID
}
