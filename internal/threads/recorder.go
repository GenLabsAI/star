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
	"database/sql"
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
	// apiEventLimitBytes is the account API's cap on one event. The client
	// leaves room below it for the JSON envelope.
	apiEventLimitBytes = 256 * 1024
)

// Shortening is the record of one event cut to fit the API's 256 KiB
// event limit. It travels in the event payload under "shortened", so the
// account record says what was cut and by how much, and the TUI shows the
// same line. The limit itself is unchanged.
type Shortening struct {
	What             string `json:"what"`
	EventBytesBefore int    `json:"event_bytes_before"`
	EventBytesAfter  int    `json:"event_bytes_after"`
	LimitBytes       int    `json:"limit_bytes"`
	Cuts             []Cut  `json:"cuts"`
}

// Cut is one part of an event that the limit shortened. A part the limit
// dropped entirely reports zero bytes after.
type Cut struct {
	What        string `json:"what"`
	Part        int    `json:"part"`
	BytesBefore int    `json:"bytes_before"`
	BytesAfter  int    `json:"bytes_after"`
}

// Line is the one line a reader sees for this cut.
func (s Shortening) Line() string {
	return fmt.Sprintf("… shortened to fit the %s event limit (%s -> %s)",
		humanSize(apiEventLimitBytes), humanSize(s.EventBytesBefore), humanSize(s.EventBytesAfter))
}

// ShortenedNote tells the UI that one event was cut to fit the limit. The
// note is the line to show; the record is what the event carries.
type ShortenedNote struct {
	SessionID string     `json:"session_id"`
	MessageID string     `json:"message_id,omitempty"`
	Note      string     `json:"note"`
	Shortened Shortening `json:"shortened"`
}

// ErrNoProjectKey is reported when a signed-in user works in a folder
// with no git remote. There is no honest project key then, so the
// transcript stays local. It is never shown as a turn error.
var ErrNoProjectKey = errors.New("this folder has no git remote, so its threads are not saved to your account")

// Recorder keeps the account thread for each session and appends to it.
type Recorder struct {
	mu         sync.Mutex
	durable    *localStore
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
	// onShortened, when set, is told about every event the limit cut.
	onShortened func(ShortenedNote)
	// shortenedSeen keeps one note per message, however many times its
	// state is appended.
	shortenedSeen map[string]bool
}

// sessionThread is the cursor and in-flight work for one session.
type sessionThread struct {
	mu       sync.Mutex
	id       string
	threadID string
	source   string
	lastSeq  int64
	pending  []queuedEvent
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

// queuedEvent is one event waiting to be sent. The id names its row in
// thread_outbox, and is zero when there is no durable store.
type queuedEvent struct {
	id      int64
	kind    string
	payload map[string]any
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
	return NewRecorderWithConn(dataDir, projectDir, machine, nil)
}

// NewRecorderWithConn builds a recorder that keeps its cursor and
// unsent queue in the local SQLite database.
func NewRecorderWithConn(dataDir, projectDir, machine string, conn *sql.DB) *Recorder {
	return &Recorder{
		dataDir:    dataDir,
		projectDir: projectDir,
		machine:    machine,
		durable:    newLocalStore(conn),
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
	// The client exists as soon as the account is signed in, so team
	// routes work even in a folder with no git remote.
	r.client = NewClient(cloud.APIBaseURL(), sessionID, apiKey)
	r.signedIn = true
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
	go r.resumePending(ctx)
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

// OnShortened installs the listener for cut events. The recorder calls it
// from its append worker, so it must not block.
func (r *Recorder) OnShortened(fn func(ShortenedNote)) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.onShortened = fn
}

// noteShortened records the cut for one message and tells the listener
// once, so a message that is appended several times shows one note.
func (r *Recorder) noteShortened(sessionID string, payload map[string]any, shortening Shortening) {
	messageID, _ := payload["message_id"].(string)
	key := sessionID + "\x00" + messageID
	if messageID == "" {
		key += "\x00" + shortening.Line()
	}
	r.mu.Lock()
	if r.shortenedSeen == nil || len(r.shortenedSeen) > 10000 {
		// One entry per cut message is enough to keep a note unique; the
		// cap keeps a very long-lived app from growing the map forever.
		r.shortenedSeen = map[string]bool{}
	}
	seen := r.shortenedSeen[key]
	r.shortenedSeen[key] = true
	listener := r.onShortened
	r.mu.Unlock()
	if seen || listener == nil {
		return
	}
	listener(ShortenedNote{
		SessionID: sessionID,
		MessageID: messageID,
		Note:      shortening.Line(),
		Shortened: shortening,
	})
}

// UseClient installs a client directly, for tests and for the real-API
// run. It marks the recorder signed in.
func (r *Recorder) UseClient(client *Client, projectKey string) {
	r.mu.Lock()
	r.client = client
	r.projectKey = projectKey
	r.signedIn = client != nil
	r.mu.Unlock()
	r.resumePending(context.Background())
}

// state returns the per-session state, making it on first use.
func (r *Recorder) state(sessionID string) *sessionThread {
	r.mu.Lock()
	defer r.mu.Unlock()
	st, ok := r.sessions[sessionID]
	if !ok {
		st = &sessionThread{id: sessionID, source: "local"}
		if r.durable != nil {
			if events, err := r.durable.loadEvents(sessionID); err != nil {
				slog.Warn("Failed to read queued thread events", "session", sessionID, "error", err)
			} else {
				st.pending = events
			}
		}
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
	if r.durable != nil {
		return r.durable.readThread(sessionID)
	}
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
	if r.durable != nil {
		return r.durable.writeThread(sessionID, stored)
	}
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
	if r.durable != nil {
		if err := r.durable.deleteThread(sessionID); err != nil {
			slog.Warn("Failed to delete the thread cursor", "session", sessionID, "error", err)
		}
		return
	}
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
	if r.ProjectKey() == "" {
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
		var shortening *Shortening
		payload, shortening = fitPayload(payload)
		if shortening != nil {
			r.noteShortened(st.id, payload, *shortening)
		}
	}
	event := queuedEvent{kind: kind, payload: payload}
	if r.durable != nil {
		id, err := r.durable.appendEvent(st.id, kind, payload)
		if err != nil {
			slog.Warn("Failed to queue the thread event", "session", st.id, "kind", kind, "error", err)
		} else {
			event.id = id
		}
	}
	st.pending = append(st.pending, event)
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
			batch[i] = OutgoingEvent{
				Sequence: st.lastSeq + int64(i) + 1,
				Kind:     event.kind,
				Payload:  event.payload,
			}
		}
		callCtx, cancel := context.WithTimeout(ctx, appendTimeout)
		result, err := client.AppendEvents(callCtx, st.threadID, batch)
		cancel()
		if err == nil {
			st.lastSeq = result.LastSequence
			ids := make([]int64, 0, len(st.pending))
			for _, event := range st.pending {
				if event.id != 0 {
					ids = append(ids, event.id)
				}
			}
			st.pending = nil
			stored := index{
				ThreadID:     st.threadID,
				ProjectKey:   r.ProjectKey(),
				Source:       st.source,
				LastSequence: st.lastSeq,
			}
			if r.durable != nil {
				if err := r.durable.ack(st.id, stored, ids); err != nil {
					slog.Warn("Failed to confirm the sent thread events", "session", st.id, "error", err)
				}
			} else {
				_ = r.writeIndex(st.id, stored)
			}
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
	r.ensureWorker(st)
	st.queue <- queueItem{kind: kind, payload: payload}
}

func (r *Recorder) ensureWorker(st *sessionThread) {
	st.once.Do(func() {
		st.queue = make(chan queueItem, queueDepth)
		go r.worker(st)
	})
}

// Flush waits until every async append for the session has been sent. It
// is meant for shutdown and tests, not for a turn path.
func (r *Recorder) Flush(ctx context.Context, sessionID string) error {
	if _, ok := r.accountClient(); !ok {
		return nil
	}
	st := r.state(sessionID)
	r.ensureWorker(st)
	done := make(chan error, 1)
	st.queue <- queueItem{done: done}
	select {
	case err := <-done:
		return err
	case <-ctx.Done():
		return ctx.Err()
	}
}

// FlushAll waits until every asynchronous append this process queued is sent.
// It is called on shutdown before the database closes, so a sent event is
// acknowledged in the same process and is not sent again on the next start.
func (r *Recorder) FlushAll(ctx context.Context) {
	if _, ok := r.accountClient(); !ok {
		return
	}
	r.mu.Lock()
	ids := make([]string, 0, len(r.sessions))
	for id := range r.sessions {
		ids = append(ids, id)
	}
	r.mu.Unlock()
	for _, id := range ids {
		if err := r.Flush(ctx, id); err != nil {
			slog.Warn("Thread events stayed queued on shutdown", "session", id, "error", err)
		}
	}
}

// resumePending sends events left in the local queue by a previous run, in
// the order they were queued. A failed send keeps them for the next try.
func (r *Recorder) resumePending(ctx context.Context) {
	if r.durable == nil {
		return
	}
	if _, ok := r.accountClient(); !ok {
		return
	}
	if r.ProjectKey() == "" {
		return
	}
	sessions, err := r.durable.pendingSessions()
	if err != nil {
		slog.Warn("Failed to read queued thread sessions", "error", err)
		return
	}
	for _, sessionID := range sessions {
		st := r.state(sessionID)
		st.mu.Lock()
		if len(st.pending) > 0 {
			if err := r.flushLocked(ctx, st); err != nil {
				slog.Warn("Thread event stayed queued", "session", sessionID, "error", err)
			}
		}
		st.mu.Unlock()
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

// FitPayload trims an event payload to the API's event limit and records
// the cut. Backfill uses it so copied events have the same shape as live
// events.
func FitPayload(payload map[string]any) (map[string]any, *Shortening) {
	return fitPayload(payload)
}

// fitPayload trims the payload until it fits the event limit and records
// the cut. A trimmed payload is still a readable transcript; a refused one
// would lose the event. Nothing is cut without a trace: the sizes before
// and after, the limit and the parts touched travel in the payload under
// "shortened", and the TUI shows the same line.
func fitPayload(payload map[string]any) (map[string]any, *Shortening) {
	data, err := json.Marshal(payload)
	if err != nil || len(data) <= maxPayloadBytes {
		return payload, nil
	}
	before := len(data)
	parts, _ := payload["parts"].([]map[string]any)

	// Remember what the text parts held, then halve them until the payload
	// fits. The event still lands, shorter, and the cut is recorded.
	wasBytes := map[int]int{}
	var textParts []int
	for i := range parts {
		for _, key := range []string{"text", "content"} {
			if text, ok := parts[i][key].(string); ok && text != "" {
				wasBytes[i] = len(text)
				textParts = append(textParts, i)
				break
			}
		}
	}
	for halveParts(parts) {
		data, err = json.Marshal(payload)
		if err == nil && len(data) <= maxPayloadBytes {
			return withShortening(payload, partCuts(parts, textParts, wasBytes), before, len(data))
		}
	}

	// Still too big: drop trailing parts until it fits.
	cuts := partCuts(parts, textParts, wasBytes)
	limit := len(parts) - 1
	for limit > 1 {
		trimmed := append([]map[string]any{}, parts[:limit]...)
		payload["parts"] = trimmed
		data, err = json.Marshal(payload)
		if err == nil && len(data) <= maxPayloadBytes {
			break
		}
		limit--
	}
	if kept, ok := payload["parts"].([]map[string]any); ok {
		for i := len(kept); i < len(parts); i++ {
			cuts = append(cuts, Cut{
				What:        partWhat(parts[i]),
				Part:        i,
				BytesBefore: partBytes(parts[i]),
				BytesAfter:  0,
			})
		}
	}
	return withShortening(payload, cuts, before, len(data))
}

// halveParts halves every text field of every part, and reports whether
// anything changed. A part already too small to matter is left alone, so
// repeated rounds always end.
func halveParts(parts []map[string]any) bool {
	changed := false
	for i := range parts {
		for _, key := range []string{"text", "content"} {
			text, ok := parts[i][key].(string)
			if !ok || len(text) <= 64 {
				continue
			}
			next := truncate(text, len(text)/2)
			if next == text {
				continue
			}
			parts[i][key] = next
			changed = true
		}
	}
	return changed
}

// partCuts records the parts whose text was halved, with the size they held
// and the size they hold now.
func partCuts(parts []map[string]any, indexes []int, wasBytes map[int]int) []Cut {
	cuts := make([]Cut, 0, len(indexes))
	for _, i := range indexes {
		cuts = append(cuts, Cut{
			What:        partWhat(parts[i]),
			Part:        i,
			BytesBefore: wasBytes[i],
			BytesAfter:  partBytes(parts[i]),
		})
	}
	return cuts
}

// withShortening writes the record into the payload. The final size is
// measured with the record in it, so the numbers describe the event the
// account actually keeps.
func withShortening(payload map[string]any, cuts []Cut, before, after int) (map[string]any, *Shortening) {
	if len(cuts) == 0 {
		return payload, nil
	}
	shortening := Shortening{
		What:             cutWhat(cuts),
		EventBytesBefore: before,
		EventBytesAfter:  after,
		LimitBytes:       maxPayloadBytes,
		Cuts:             cuts,
	}
	payload["shortened"] = shortening
	if data, err := json.Marshal(payload); err == nil {
		shortening.EventBytesAfter = len(data)
		payload["shortened"] = shortening
	}
	return payload, &shortening
}

// partWhat names a part the way a reader thinks of it. The name comes from
// the part type, never from its text.
func partWhat(part map[string]any) string {
	kind, _ := part["type"].(string)
	name, _ := part["name"].(string)
	switch kind {
	case "text":
		return "message"
	case "reasoning":
		return "reasoning"
	case "tool_result":
		if name != "" {
			return name + " output"
		}
		return "tool output"
	case "shell_command":
		return "shell output"
	case "subagent_report":
		return "subagent report"
	case "tool_call":
		switch name {
		case "write", "edit", "multiedit", "create":
			return "file content"
		}
		return "tool input"
	}
	return "part"
}

// cutWhat joins the names of what was cut, once each.
func cutWhat(cuts []Cut) string {
	names := make([]string, 0, len(cuts))
	seen := map[string]bool{}
	for _, cut := range cuts {
		if seen[cut.What] {
			continue
		}
		seen[cut.What] = true
		names = append(names, cut.What)
	}
	return strings.Join(names, ", ")
}

// partBytes is the text size of a part that the limit dropped.
func partBytes(part map[string]any) int {
	for _, key := range []string{"text", "content", "input"} {
		if value, ok := part[key].(string); ok {
			return len(value)
		}
	}
	return 0
}

// humanSize is a short size a person can read at a glance.
func humanSize(n int) string {
	if n < 1024 {
		return fmt.Sprintf("%d B", n)
	}
	return fmt.Sprintf("%d KiB", (n+1023)/1024)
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
