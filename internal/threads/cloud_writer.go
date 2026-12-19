package threads

// CloudWriter records a run that happens in the cloud on the account
// (GenLabsAI/star#52, step 4).
//
// The writer owns the thread, the turn (run), each message and event, and
// optional helper runs. A signed-in credential creates the thread with
// source "cloud", so it appears in the account as the owner's own thread;
// a minted deca_run_ token then writes its events and settles its run.
//
// A run also holds a lease. It sends a heartbeat while it is alive, and
// any signed-in client can sweep active cloud runs whose lease expired so
// a dead cloud process does not leave a thread stuck as running. Helper
// routes fall back to helper_run events on older APIs. Every heartbeat
// also records a run_heartbeat event, so a sweep can see liveness from the
// transcript even when the account API does not return the run's lease
// fields on reads.

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"strings"
	"sync"
	"time"

	"github.com/charmbracelet/crush/internal/message"
)

const (
	// DefaultHeartbeatInterval is how often a live cloud run renews its lease.
	DefaultHeartbeatInterval = 15 * time.Second
	// DefaultLeaseTTL is how long a run may go without a heartbeat before a
	// sweep settles it as failed.
	DefaultLeaseTTL = 60 * time.Second
)

// CloudWriter writes one cloud run to the account.
type CloudWriter struct {
	mu sync.Mutex

	owner     *Client
	runClient *Client
	machine   string
	model     string

	threadID   string
	projectKey string
	title      string
	runID      string
	runToken   string

	lastSeq      int64
	lastSeqKnown bool

	heartbeatInterval time.Duration
	leaseTTL          time.Duration
	now               func() time.Time
	helperNames       map[string]string

	hbCancel context.CancelFunc
	hbDone   chan struct{}
}

// NewCloudWriter builds a writer for one cloud process. client is the
// signed-in user credential that can create threads and runs.
func NewCloudWriter(client *Client, machine, model string) *CloudWriter {
	return &CloudWriter{
		owner:             client,
		machine:           machine,
		model:             model,
		heartbeatInterval: DefaultHeartbeatInterval,
		leaseTTL:          DefaultLeaseTTL,
		now:               time.Now,
		helperNames:       map[string]string{},
	}
}

// SetLease changes the heartbeat interval and lease lifetime. Tests use a
// short lease; normal runs use the defaults.
func (w *CloudWriter) SetLease(interval, ttl time.Duration) {
	w.mu.Lock()
	defer w.mu.Unlock()
	if interval > 0 {
		w.heartbeatInterval = interval
	}
	if ttl > 0 {
		w.leaseTTL = ttl
	}
}

// ThreadID returns the account thread this writer writes to.
func (w *CloudWriter) ThreadID() string {
	w.mu.Lock()
	defer w.mu.Unlock()
	return w.threadID
}

// RunID returns the account run this writer owns.
func (w *CloudWriter) RunID() string {
	w.mu.Lock()
	defer w.mu.Unlock()
	return w.runID
}

// OpenThread creates a cloud thread owned by the signed-in user, or
// adopts an existing thread id.
func (w *CloudWriter) OpenThread(ctx context.Context, projectKey, title string) (Thread, error) {
	w.mu.Lock()
	defer w.mu.Unlock()
	if w.threadID != "" {
		snapshot, err := w.owner.GetThread(ctx, w.threadID, 0)
		if err != nil {
			return Thread{}, err
		}
		w.lastSeq = snapshot.LastSequence
		w.lastSeqKnown = true
		return snapshot.Thread, nil
	}
	if w.owner == nil {
		return Thread{}, errors.New("Cloud writer needs a signed-in credential to create a thread")
	}
	thread, err := w.owner.CreateThread(ctx, projectKey, "cloud", title)
	if err != nil {
		return Thread{}, err
	}
	w.threadID = thread.ID
	w.projectKey = projectKey
	w.title = title
	w.lastSeq = 0
	w.lastSeqKnown = true
	return thread, nil
}

// BindThread points the writer at an existing account thread.
func (w *CloudWriter) BindThread(ctx context.Context, threadID string) error {
	w.mu.Lock()
	defer w.mu.Unlock()
	if threadID == "" {
		return errors.New("Cloud writer needs a thread id")
	}
	client := w.clientLocked()
	snapshot, err := client.GetThread(ctx, threadID, 0)
	if err != nil {
		return err
	}
	w.threadID = threadID
	w.lastSeq = snapshot.LastSequence
	w.lastSeqKnown = true
	return nil
}

// BindRun attaches a run that was created elsewhere, for example by the
// cloud hub or a Star client before the cloud turn started. token is the
// minted deca_run_ token; the writer uses it for events and run updates.
func (w *CloudWriter) BindRun(ctx context.Context, threadID, runID, token string) error {
	if threadID == "" || runID == "" {
		return errors.New("Cloud writer needs a thread id and a run id")
	}
	w.mu.Lock()
	defer w.mu.Unlock()
	w.threadID = threadID
	w.runID = runID
	w.runToken = strings.TrimSpace(token)
	if w.owner == nil {
		return errors.New("Cloud writer needs an account client")
	}
	if w.runToken != "" {
		w.runClient = w.owner.WithRunToken(w.runToken, threadID)
	} else {
		w.runClient = w.owner
	}
	snapshot, err := w.runClient.GetThread(ctx, threadID, 0)
	if err != nil {
		return err
	}
	w.lastSeq = snapshot.LastSequence
	w.lastSeqKnown = true
	return nil
}

// StartTurn creates the cloud thread when needed, creates a run (the
// turn) in it, marks it running, and binds its run token. The returned
// thread is the owner's own account thread with source "cloud".
func (w *CloudWriter) StartTurn(ctx context.Context, projectKey, title, model string) (Thread, RunMint, error) {
	w.mu.Lock()
	defer w.mu.Unlock()
	if w.owner == nil {
		return Thread{}, RunMint{}, errors.New("Cloud writer needs a signed-in credential to start a turn")
	}
	if w.threadID == "" {
		if projectKey == "" {
			return Thread{}, RunMint{}, errors.New("Cloud writer needs a project key to create a thread")
		}
		thread, err := w.owner.CreateThread(ctx, projectKey, "cloud", title)
		if err != nil {
			return Thread{}, RunMint{}, err
		}
		w.threadID = thread.ID
		w.projectKey = projectKey
		w.title = title
		w.lastSeq = 0
		w.lastSeqKnown = true
	} else if !w.lastSeqKnown {
		snapshot, err := w.owner.GetThread(ctx, w.threadID, 0)
		if err != nil {
			return Thread{}, RunMint{}, err
		}
		w.lastSeq = snapshot.LastSequence
		w.lastSeqKnown = true
	}
	if model == "" {
		model = w.model
	}
	if model != "" {
		w.model = model
	}
	minted, err := w.owner.CreateRun(ctx, w.threadID, w.machine, model)
	if err != nil {
		return Thread{}, RunMint{}, err
	}
	w.runID = minted.Run.ID
	w.runToken = minted.RunToken
	if w.runToken != "" {
		w.runClient = w.owner.WithRunToken(w.runToken, w.threadID)
	} else {
		w.runClient = w.owner
	}
	if _, err := w.runClient.PatchRun(ctx, w.runID, RunRunning); err != nil {
		return Thread{}, RunMint{}, fmt.Errorf("Failed to mark the cloud run running: %w", err)
	}
	minted.Run.State = RunRunning
	snapshot, err := w.owner.GetThread(ctx, w.threadID, 0)
	if err != nil {
		return Thread{ID: w.threadID, ProjectKey: w.projectKey, Source: "cloud", Title: w.title}, minted, nil
	}
	return snapshot.Thread, minted, nil
}

// AppendMessage writes one message as a message event on the cloud run's
// thread.
func (w *CloudWriter) AppendMessage(ctx context.Context, msg message.Message) error {
	return w.AppendEvent(ctx, EventKindMessage, MessagePayload(msg))
}

// AppendEvent writes one event to the thread, assigning the next sequence
// from the server cursor and retrying once at a stale sequence.
func (w *CloudWriter) AppendEvent(ctx context.Context, kind string, payload map[string]any) error {
	w.mu.Lock()
	defer w.mu.Unlock()
	return w.appendEventLocked(ctx, kind, payload)
}

func (w *CloudWriter) appendEventLocked(ctx context.Context, kind string, payload map[string]any) error {
	if w.threadID == "" {
		return errors.New("Cloud writer has no thread yet")
	}
	client := w.clientLocked()
	if client == nil {
		return errors.New("Cloud writer has no account client")
	}
	if payload == nil {
		payload = map[string]any{}
	}
	if len(payload) > 0 {
		payload, _ = fitPayload(payload)
	}
	if !w.lastSeqKnown {
		snapshot, err := client.GetThread(ctx, w.threadID, 0)
		if err != nil {
			return err
		}
		w.lastSeq = snapshot.LastSequence
		w.lastSeqKnown = true
	}
	for attempt := 1; attempt <= 2; attempt++ {
		event := OutgoingEvent{
			Sequence: w.lastSeq + 1,
			Kind:     kind,
			Payload:  payload,
		}
		result, err := client.AppendEvents(ctx, w.threadID, []OutgoingEvent{event})
		if err == nil {
			w.lastSeq = result.LastSequence
			w.lastSeqKnown = true
			return nil
		}
		var stale *StaleError
		if !errors.As(err, &stale) || attempt == 2 {
			return err
		}
		w.lastSeq = stale.LastSequence
	}
	return errors.New("Cloud writer could not append the event")
}

// CreateHelper records a helper run under the current run. It first calls
// POST /deca/v1/runs/<run_id>/helpers. While that route is missing it
// records a helper_run event, which Watchtower already reads.
func (w *CloudWriter) CreateHelper(ctx context.Context, name string) (HelperRun, error) {
	w.mu.Lock()
	defer w.mu.Unlock()
	if w.runID == "" {
		return HelperRun{}, errors.New("Cloud writer has no run yet")
	}
	client := w.clientLocked()
	helper, err := client.CreateHelperRun(ctx, w.runID, name)
	if err == nil {
		w.helperNames[helper.ID] = name
		return helper, nil
	}
	if !errors.Is(err, ErrRouteMissing) {
		return HelperRun{}, err
	}
	id := newHelperID()
	w.helperNames[id] = name
	if err := w.appendEventLocked(ctx, EventKindHelper, map[string]any{
		"helper_id": id,
		"name":      name,
		"state":     RunCreated,
	}); err != nil {
		return HelperRun{}, err
	}
	return HelperRun{ID: id, ParentRunID: w.runID, Name: name, State: RunCreated}, nil
}

// UpdateHelper changes a helper run's state through PATCH
// /deca/v1/helpers/<id> when that route exists, or appends a helper_run
// event while it is missing.
func (w *CloudWriter) UpdateHelper(ctx context.Context, helperID, state string) (HelperRun, error) {
	w.mu.Lock()
	defer w.mu.Unlock()
	if helperID == "" {
		return HelperRun{}, errors.New("Cloud writer needs a helper id")
	}
	client := w.clientLocked()
	helper, err := client.UpdateHelperRun(ctx, helperID, state)
	if err == nil {
		return helper, nil
	}
	if !errors.Is(err, ErrRouteMissing) {
		return HelperRun{}, err
	}
	name := w.helperNames[helperID]
	payload := map[string]any{
		"helper_id": helperID,
		"state":     state,
	}
	if name != "" {
		payload["name"] = name
	}
	if err := w.appendEventLocked(ctx, EventKindHelper, payload); err != nil {
		return HelperRun{}, err
	}
	return HelperRun{ID: helperID, ParentRunID: w.runID, Name: name, State: state}, nil
}

// Heartbeat renews the run's lease. It calls POST
// /deca/v1/runs/<run_id>/heartbeat when that route exists, and always
// appends a run_heartbeat event that carries the lease expiry, so a later
// sweep can tell a live run from a dead one even when the API does not
// return the run's lease fields on reads.
func (w *CloudWriter) Heartbeat(ctx context.Context) error {
	w.mu.Lock()
	defer w.mu.Unlock()
	if w.runID == "" {
		return errors.New("Cloud writer has no run yet")
	}
	client := w.clientLocked()
	seconds := int(w.leaseTTL / time.Second)
	if seconds < 1 {
		seconds = 1
	}
	err := client.HeartbeatRun(ctx, w.runID, seconds)
	if err != nil && !errors.Is(err, ErrRouteMissing) {
		return err
	}
	now := w.now().UTC()
	payload := map[string]any{
		"run_id":           w.runID,
		"at":               now.Format(time.RFC3339Nano),
		"lease_expires_at": now.Add(w.leaseTTL).Format(time.RFC3339Nano),
		"lease_seconds":    seconds,
	}
	return w.appendEventLocked(ctx, EventKindHeartbeat, payload)
}

// StartHeartbeat sends a heartbeat at the writer's interval until ctx
// ends or StopHeartbeat is called.
func (w *CloudWriter) StartHeartbeat(ctx context.Context) {
	w.StopHeartbeat()
	hbCtx, cancel := context.WithCancel(ctx)
	done := make(chan struct{})
	w.mu.Lock()
	interval := w.heartbeatInterval
	w.hbCancel = cancel
	w.hbDone = done
	w.mu.Unlock()
	go func() {
		defer close(done)
		ticker := time.NewTicker(interval)
		defer ticker.Stop()
		for {
			select {
			case <-hbCtx.Done():
				return
			case <-ticker.C:
				callCtx, callCancel := context.WithTimeout(hbCtx, 5*time.Second)
				err := w.Heartbeat(callCtx)
				callCancel()
				if err != nil && hbCtx.Err() == nil {
					slog.Warn("Cloud run heartbeat failed", "run", w.RunID(), "error", err)
				}
			}
		}
	}()
}

// StopHeartbeat stops the heartbeat loop and waits for it to exit.
func (w *CloudWriter) StopHeartbeat() {
	w.mu.Lock()
	cancel := w.hbCancel
	done := w.hbDone
	w.hbCancel = nil
	w.hbDone = nil
	w.mu.Unlock()
	if cancel != nil {
		cancel()
	}
	if done != nil {
		<-done
	}
}

// Settle ends the run with a final state and stops its heartbeat.
func (w *CloudWriter) Settle(ctx context.Context, state string) error {
	w.StopHeartbeat()
	w.mu.Lock()
	defer w.mu.Unlock()
	if w.runID == "" {
		return errors.New("Cloud writer has no run yet")
	}
	client := w.clientLocked()
	if client == nil {
		return errors.New("Cloud writer has no account client")
	}
	_, err := client.PatchRun(ctx, w.runID, state)
	return err
}

func (w *CloudWriter) clientLocked() *Client {
	if w.runClient != nil {
		return w.runClient
	}
	return w.owner
}

func newHelperID() string {
	var buf [8]byte
	if _, err := rand.Read(buf[:]); err != nil {
		return fmt.Sprintf("helper-%d", time.Now().UnixNano())
	}
	return "helper-" + hex.EncodeToString(buf[:])
}

// SettledRun is one stale cloud run that a sweep settled.
type SettledRun struct {
	ThreadID string `json:"thread_id"`
	RunID    string `json:"run_id"`
	State    string `json:"state"`
	LastSeen string `json:"last_seen"`
}

// SweepStaleRuns marks active cloud runs failed when their heartbeat lease
// expired. Only cloud threads are swept, and only runs whose last
// heartbeat (or last thread event, or start time) is older than ttl.
func SweepStaleRuns(ctx context.Context, client *Client, projectKey string, ttl time.Duration, now time.Time) ([]SettledRun, error) {
	if client == nil {
		return nil, nil
	}
	if ttl <= 0 {
		ttl = DefaultLeaseTTL
	}
	if now.IsZero() {
		now = time.Now()
	}
	accountThreads, err := client.ListThreads(ctx, projectKey, "")
	if err != nil {
		return nil, fmt.Errorf("Failed to list threads for the run sweep: %w", err)
	}
	cloudThreads := make(map[string]Thread)
	for _, thread := range accountThreads {
		if thread.Source == "cloud" {
			cloudThreads[thread.ID] = thread
		}
	}
	if len(cloudThreads) == 0 {
		return nil, nil
	}
	runs, err := client.ListRuns(ctx, "", "")
	if err != nil {
		return nil, fmt.Errorf("Failed to list runs for the run sweep: %w", err)
	}
	snapshots := make(map[string]Snapshot)
	var settled []SettledRun
	for _, run := range runs {
		if _, ok := cloudThreads[run.ThreadID]; !ok {
			continue
		}
		switch run.State {
		case RunCreated, RunRunning, RunWaiting:
		default:
			continue
		}
		snapshot, ok := snapshots[run.ThreadID]
		if !ok {
			snapshot, err = client.GetThread(ctx, run.ThreadID, transcriptWindow)
			if err != nil {
				continue
			}
			snapshots[run.ThreadID] = snapshot
		}
		last, ok := lastActivityForRun(run, snapshot)
		if !ok {
			continue
		}
		if now.Sub(last) <= ttl {
			continue
		}
		updated, err := client.PatchRun(ctx, run.ID, RunFailed)
		if err != nil {
			continue
		}
		settled = append(settled, SettledRun{
			ThreadID: run.ThreadID,
			RunID:    run.ID,
			State:    updated.State,
			LastSeen: last.UTC().Format(time.RFC3339Nano),
		})
	}
	return settled, nil
}

// lastActivityForRun finds the newest sign of life for one run: its run
// lease when the API carries it, its own heartbeat event, any thread event
// after the run began, or its start.
func lastActivityForRun(run Run, snapshot Snapshot) (time.Time, bool) {
	var last time.Time
	mark := func(t time.Time) {
		if !t.IsZero() && t.After(last) {
			last = t
		}
	}
	start, startOK := parseRecordTime(run.StartedAt)
	if startOK {
		mark(start)
	}
	if beat, ok := parseRecordTime(run.LastHeartbeatAt); ok {
		mark(beat)
	}
	if expiry, ok := parseRecordTime(run.LeaseExpiresAt); ok && run.LeaseSeconds > 0 {
		mark(expiry.Add(-time.Duration(run.LeaseSeconds) * time.Second))
	}
	for _, event := range snapshot.Events {
		eventTime, timeOK := parseRecordTime(event.CreatedAt)
		if event.Kind == EventKindHeartbeat {
			var payload struct {
				RunID string `json:"run_id"`
				At    string `json:"at"`
			}
			if json.Unmarshal(event.Payload, &payload) == nil {
				if payload.RunID == "" || payload.RunID == run.ID {
					if at, ok := parseRecordTime(payload.At); ok {
						mark(at)
					} else if timeOK {
						mark(eventTime)
					}
				}
			}
			continue
		}
		if !timeOK {
			continue
		}
		if startOK && eventTime.Before(start) {
			continue
		}
		mark(eventTime)
	}
	if last.IsZero() {
		return time.Time{}, false
	}
	return last, true
}
