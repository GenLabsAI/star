// Package threads makes every conversation a record the GenLabs account
// owns (GenLabsAI/star#52).
//
// A thread is one conversation: the owner, the project key
// (github.com/owner/name), where it came from (local or cloud), a title,
// a state and its timestamps. Its transcript is an append-only event log
// with sequence numbers that only go forward. A run is one agent turn
// inside that thread, and it keeps its state with no client attached.
//
// Signed out, nothing here touches the network: the local session store
// stays the only transcript, exactly as before. Signed in, the thread
// lives in the account, and the laptop keeps only the cursor that points
// at it.
package threads

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"
)

const (
	threadsRoute = "/deca/v1/threads"
	runsRoute    = "/deca/v1/runs"
	helpersRoute = "/deca/v1/helpers"

	// DeviceHeader identifies the laptop that started a local run. The
	// account API refuses to control a local run without this header.
	DeviceHeader = "X-Star-Device-Id"

	// RunTokenPrefix marks a short-lived credential minted by
	// POST /deca/v1/threads/{id}/runs. A run token reaches only its own
	// thread's events and runs.
	RunTokenPrefix = "deca_run_"

	// Event and run kinds kept in step with the API.
	EventKindMessage = "message"
	// EventKindHelper records a helper run's state in the parent thread.
	EventKindHelper = "helper_run"
	// EventKindAction records who acted on a thread (prompt, answer, cancel).
	EventKindAction = "action"
	// EventKindHeartbeat is a legacy event from older Star cloud runs. It is
	// no longer written: the run lease lives on the run object, and older
	// backends without lease fields are the only ones that still read it.
	EventKindHeartbeat = "run_heartbeat"

	// RunCreated is the state a run has the instant it is inserted.
	RunCreated = "created"
	RunRunning = "running"
	RunWaiting = "waiting"
	RunDone    = "done"
	RunFailed  = "failed"
	RunStopped = "stopped"
)

// Thread is one conversation as the API carries it.
type Thread struct {
	ID          string `json:"id"`
	ProjectKey  string `json:"project_key"`
	Source      string `json:"source"`
	Title       string `json:"title"`
	State       string `json:"state"`
	CreatedAt   string `json:"created_at"`
	UpdatedAt   string `json:"updated_at"`
	LastEventAt string `json:"last_event_at"`
	Visibility  string `json:"visibility,omitempty"`
	Role        string `json:"role,omitempty"`

	// AccountSection says where the account thread list puts the thread:
	// "yours", "shared" or "team". AccountThreads fills it in; the API
	// does not send it.
	AccountSection string         `json:"-"`
	Permissions    PermissionList `json:"permissions,omitempty"`
	TeamID         string         `json:"team_id,omitempty"`
	TeamName       string         `json:"team_name,omitempty"`
}

// VisibilityLabel is the plain word a thread row shows for who can see
// the thread: "team-public" for a shared team thread, "private" for a
// thread only its owner and the people directly on it can open.
func (t Thread) VisibilityLabel() string {
	switch strings.ToLower(strings.TrimSpace(t.Visibility)) {
	case "private":
		return "private"
	case "public", "team-public":
		return "team-public"
	}
	return ""
}

// Run is one agent turn as the API carries it.
type Run struct {
	ID              string `json:"id"`
	ThreadID        string `json:"thread_id"`
	Machine         string `json:"machine"`
	Model           string `json:"model"`
	State           string `json:"state"`
	StartedAt       string `json:"started_at"`
	EndedAt         string `json:"ended_at"`
	DeviceID        string `json:"device_id,omitempty"`
	Local           bool   `json:"local,omitempty"`
	LastHeartbeatAt string `json:"last_heartbeat_at,omitempty"`
	LeaseExpiresAt  string `json:"lease_expires_at,omitempty"`
	LeaseSeconds    int    `json:"lease_seconds,omitempty"`
}

// HasLease reports whether the backend returned lease fields on this run.
// When true, the backend's own read-time sweep decides if the lease expired.
func (r Run) HasLease() bool {
	return strings.TrimSpace(r.LastHeartbeatAt) != "" ||
		strings.TrimSpace(r.LeaseExpiresAt) != "" ||
		r.LeaseSeconds > 0
}

// Event is one append-only transcript entry.
type Event struct {
	ID        int64           `json:"id"`
	ThreadID  string          `json:"thread_id"`
	Sequence  int64           `json:"sequence"`
	Kind      string          `json:"kind"`
	Payload   json.RawMessage `json:"payload"`
	CreatedAt string          `json:"created_at"`
}

// OutgoingEvent is one event in an append batch: the sequence the writer
// assigned, the kind, and the payload object.
type OutgoingEvent struct {
	Sequence int64          `json:"sequence"`
	Kind     string         `json:"kind"`
	Payload  map[string]any `json:"payload"`
}

// Snapshot is one thread with its runs and newest events, plus the
// caller's role and permissions in a team thread.
type Snapshot struct {
	Thread       Thread         `json:"thread"`
	Runs         []Run          `json:"runs"`
	Events       []Event        `json:"events"`
	LastSequence int64          `json:"last_sequence"`
	Role         string         `json:"role,omitempty"`
	Permissions  PermissionList `json:"permissions,omitempty"`
	TeamID       string         `json:"team_id,omitempty"`
	TeamName     string         `json:"team_name,omitempty"`
	AccessInfo   *Access        `json:"access,omitempty"`
}

// Access merges the role and permissions the server sent at the top
// level, inside the thread, or under access.
func (s Snapshot) Access() Access {
	access := Access{Role: s.Role, Permissions: s.Permissions, Team: s.TeamLabel(), Visibility: s.Thread.Visibility}
	if access.Visibility == "" && s.AccessInfo != nil {
		access.Visibility = s.AccessInfo.Visibility
	}
	if access.Role == "" {
		access.Role = s.Thread.Role
	}
	if len(access.Permissions) == 0 {
		access.Permissions = s.Thread.Permissions
	}
	if s.AccessInfo != nil {
		if access.Role == "" {
			access.Role = s.AccessInfo.Role
		}
		if len(access.Permissions) == 0 {
			access.Permissions = s.AccessInfo.Permissions
		}
	}
	return access
}

// TeamLabel is the team name the thread belongs to, or its id.
func (s Snapshot) TeamLabel() string {
	for _, value := range []string{s.TeamName, s.Thread.TeamName, s.TeamID, s.Thread.TeamID} {
		if strings.TrimSpace(value) != "" {
			return strings.TrimSpace(value)
		}
	}
	return ""
}

// AppendResult is what a successful append returns.
type AppendResult struct {
	Appended     int   `json:"appended"`
	LastSequence int64 `json:"last_sequence"`
}

// RunMint is what creating a run returns: the run and the short-lived
// token the cloud machine uses. RunToken is empty when the server has no
// signing secret.
type RunMint struct {
	Run          Run    `json:"run"`
	RunToken     string `json:"run_token"`
	RunExpiresAt string `json:"run_expires_at"`
}

// RegisterRunResult is what registering a local run returns. Created is
// true on the first call and false when the same device repeats the call
// for the same active run.
type RegisterRunResult struct {
	Run     Run  `json:"run"`
	Created bool `json:"created"`
}

// HelperRun is one named helper inside a parent run, as the account
// helper routes would carry it. The deployed API has the table and store
// functions but not these HTTP routes yet.
type HelperRun struct {
	ID          string `json:"id"`
	ParentRunID string `json:"parent_run_id"`
	Name        string `json:"name"`
	State       string `json:"state"`
	StartedAt   string `json:"started_at"`
	EndedAt     string `json:"ended_at,omitempty"`
}

// ErrRouteMissing means the API answered 404 or 405 for a helper or lease
// route this client knows how to call. Star falls back to thread events
// until that route is deployed.
var ErrRouteMissing = errors.New("the account API has no such helper or lease route")

// RouteMissingError names the route that is missing and its status.
type RouteMissingError struct {
	Method string
	Path   string
	Status int
}

func (e *RouteMissingError) Error() string {
	return fmt.Sprintf("The account API has no %s %s route (HTTP %d)", e.Method, e.Path, e.Status)
}

func (e *RouteMissingError) Unwrap() error { return ErrRouteMissing }

// StaleError is the 409 body: the batch went backwards, and the server
// names the sequence that is there now. Nothing was written.
type StaleError struct {
	LastSequence int64
}

func (e *StaleError) Error() string {
	return fmt.Sprintf("Thread events were stale; the newest sequence is %d", e.LastSequence)
}

// StatusError is any other non-success reply.
type StatusError struct {
	Status int
	Body   string
}

func (e *StatusError) Error() string {
	body := strings.TrimSpace(e.Body)
	if len(body) > 300 {
		body = body[:300] + "..."
	}
	if body == "" {
		return fmt.Sprintf("Thread request failed: HTTP %d", e.Status)
	}
	return fmt.Sprintf("Thread request failed: HTTP %d: %s", e.Status, body)
}

// Client talks to the thread and run routes. The user credential is the
// sessionid cookie saved by `star login`, a Bearer DECA key, or both, the
// same credential the memory client already sends.
type Client struct {
	baseURL   string
	sessionID string
	apiKey    string
	// deviceID, when set, is sent as X-Star-Device-Id so this laptop can
	// control the local runs it started.
	deviceID string

	// runToken, when set, is a deca_run_ token bound to runThreadID.
	runToken    string
	runThreadID string

	http *http.Client
}

// NewClient builds a client for one user credential.
func NewClient(baseURL, sessionID, apiKey string) *Client {
	return &Client{
		baseURL:   strings.TrimRight(baseURL, "/"),
		sessionID: sessionID,
		apiKey:    apiKey,
		http:      &http.Client{Timeout: 30 * time.Second},
	}
}

// WithRunToken returns a copy of the client that calls as the cloud
// machine holding a minted token. Such a client may touch only its own
// thread's events and its own runs.
func (c *Client) WithRunToken(token, threadID string) *Client {
	clone := *c
	clone.runToken = strings.TrimSpace(token)
	clone.runThreadID = threadID
	return &clone
}

// WithDeviceID returns a copy of the client that sends the device header
// on its requests. Use it for this laptop's own local run controls.
func (c *Client) WithDeviceID(deviceID string) *Client {
	clone := *c
	clone.deviceID = strings.TrimSpace(deviceID)
	return &clone
}

// BaseURL returns the API root, for logs and tests.
func (c *Client) BaseURL() string { return c.baseURL }

// allowedWithRunToken bounds where a minted token can travel. The server
// enforces the same rule; this check makes a mistake a local error rather
// than a request that leaks the token.
func (c *Client) allowedWithRunToken(method, path string) bool {
	if c.runToken == "" {
		return true
	}
	if c.runThreadID == "" {
		return false
	}
	own := threadsRoute + "/" + c.runThreadID
	switch method {
	case http.MethodGet:
		return path == own || path == own+"/events" || path == runsRoute ||
			(strings.HasPrefix(path, runsRoute+"/") && strings.HasSuffix(path, "/helpers"))
	case http.MethodPost:
		return path == own+"/events" ||
			(strings.HasPrefix(path, runsRoute+"/") &&
				(strings.HasSuffix(path, "/helpers") || strings.HasSuffix(path, "/heartbeat")))
	case http.MethodPatch:
		return strings.HasPrefix(path, runsRoute+"/") || strings.HasPrefix(path, helpersRoute+"/")
	}
	return false
}

// readMaxAttempts bounds retries for idempotent thread reads. Writes are
// sent once so a stale sequence or duplicate prompt is never created by a
// blind retry; the caller gets the plain error and decides.
const readMaxAttempts = 5

// Variables so tests can shrink the delays.
var (
	retryBaseDelay = time.Second
	retryMaxDelay  = 30 * time.Second
)

func retryableStatus(status int) bool {
	return status == http.StatusRequestTimeout || status == http.StatusTooEarly ||
		status == http.StatusTooManyRequests || (status >= 500 && status <= 599)
}

func nextRetryDelay(d time.Duration) time.Duration {
	d *= 2
	if d > retryMaxDelay {
		return retryMaxDelay
	}
	return d
}

func retryAfter(value string) time.Duration {
	value = strings.TrimSpace(value)
	if value == "" {
		return 0
	}
	if seconds, err := strconv.Atoi(value); err == nil && seconds > 0 {
		d := time.Duration(seconds) * time.Second
		if d > retryMaxDelay {
			return retryMaxDelay
		}
		return d
	}
	if when, err := http.ParseTime(value); err == nil {
		d := time.Until(when)
		if d <= 0 {
			return 0
		}
		if d > retryMaxDelay {
			return retryMaxDelay
		}
		return d
	}
	return 0
}

func sleepCtx(ctx context.Context, d time.Duration) bool {
	t := time.NewTimer(d)
	defer t.Stop()
	select {
	case <-t.C:
		return true
	case <-ctx.Done():
		return false
	}
}

func (c *Client) do(ctx context.Context, method, path string, query url.Values, payload any) ([]byte, int, error) {
	if !c.allowedWithRunToken(method, path) {
		return nil, 0, fmt.Errorf("A cloud run token is only valid for its own thread's events and runs, not %s %s", method, path)
	}
	var encoded []byte
	if payload != nil {
		data, err := json.Marshal(payload)
		if err != nil {
			return nil, 0, fmt.Errorf("Failed to encode the thread request: %w", err)
		}
		encoded = data
	}
	target := c.baseURL + path
	if len(query) > 0 {
		target += "?" + query.Encode()
	}
	attempts := 1
	if method == http.MethodGet {
		attempts = readMaxAttempts
	}
	delay := retryBaseDelay
	for attempt := 1; ; attempt++ {
		var body io.Reader
		if encoded != nil {
			body = bytes.NewReader(encoded)
		}
		req, err := http.NewRequestWithContext(ctx, method, target, body)
		if err != nil {
			return nil, 0, fmt.Errorf("Failed to build the thread request: %w", err)
		}
		if payload != nil {
			req.Header.Set("Content-Type", "application/json")
		}
		if c.sessionID != "" {
			req.AddCookie(&http.Cookie{Name: "sessionid", Value: c.sessionID})
		}
		switch {
		case c.runToken != "":
			req.Header.Set("Authorization", "Bearer "+c.runToken)
		case c.apiKey != "":
			req.Header.Set("Authorization", "Bearer "+c.apiKey)
		}
		req.Header.Set("User-Agent", "star-threads")
		if c.deviceID != "" {
			req.Header.Set(DeviceHeader, c.deviceID)
		}

		resp, err := c.http.Do(req)
		if err != nil {
			if ctx.Err() != nil {
				return nil, 0, ctx.Err()
			}
			if attempt >= attempts {
				return nil, 0, fmt.Errorf("Thread request failed after %d attempts: %w", attempt, err)
			}
			if !sleepCtx(ctx, delay) {
				return nil, 0, ctx.Err()
			}
			delay = nextRetryDelay(delay)
			continue
		}
		data, readErr := io.ReadAll(io.LimitReader(resp.Body, 16<<20))
		status := resp.StatusCode
		header := resp.Header.Clone()
		_ = resp.Body.Close()
		if readErr != nil {
			if ctx.Err() != nil {
				return nil, status, ctx.Err()
			}
			if attempt >= attempts {
				return nil, status, fmt.Errorf("Failed to read the thread response after %d attempts: %w", attempt, readErr)
			}
			if !sleepCtx(ctx, delay) {
				return nil, status, ctx.Err()
			}
			delay = nextRetryDelay(delay)
			continue
		}
		if retryableStatus(status) && attempt < attempts {
			// The API marks database 503s with retryable:true. A 500 that
			// says retryable:false will not fix itself, so return it at once
			// instead of stalling the caller through the whole backoff.
			var reply struct {
				Retryable *bool `json:"retryable"`
			}
			if json.Unmarshal(data, &reply) == nil && reply.Retryable != nil && !*reply.Retryable {
				return data, status, nil
			}
			wait := delay
			if after := retryAfter(header.Get("Retry-After")); after > wait {
				wait = after
			}
			if !sleepCtx(ctx, wait) {
				return data, status, ctx.Err()
			}
			delay = nextRetryDelay(delay)
			continue
		}
		return data, status, nil
	}
}

// CreateThread makes a new thread for the signed-in user.
func (c *Client) CreateThread(ctx context.Context, projectKey, source, title string) (Thread, error) {
	if source == "" {
		source = "local"
	}
	body, status, err := c.do(ctx, http.MethodPost, threadsRoute, nil, map[string]any{
		"project_key": projectKey,
		"source":      source,
		"title":       title,
		"visibility":  "private",
	})
	if err != nil {
		return Thread{}, err
	}
	if status != http.StatusCreated {
		return Thread{}, &StatusError{Status: status, Body: string(body)}
	}
	var decoded struct {
		Thread Thread `json:"thread"`
	}
	if err := json.Unmarshal(body, &decoded); err != nil {
		return Thread{}, fmt.Errorf("Failed to decode the new thread: %w", err)
	}
	return decoded.Thread, nil
}

// GetThread reads one thread with its runs and newest events.
func (c *Client) GetThread(ctx context.Context, threadID string, events int) (Snapshot, error) {
	query := url.Values{}
	if events > 0 {
		query.Set("events", fmt.Sprint(events))
	}
	body, status, err := c.do(ctx, http.MethodGet, threadsRoute+"/"+url.PathEscape(threadID), query, nil)
	if err != nil {
		return Snapshot{}, err
	}
	if status == http.StatusForbidden {
		return Snapshot{}, forbidden("You do not have access to this team thread.")
	}
	if status == http.StatusNotFound {
		return Snapshot{}, forbidden("This thread is not shared with your account. It may be private.")
	}
	if status != http.StatusOK {
		return Snapshot{}, &StatusError{Status: status, Body: string(body)}
	}
	var snapshot Snapshot
	if err := json.Unmarshal(body, &snapshot); err != nil {
		return Snapshot{}, fmt.Errorf("Failed to decode the thread: %w", err)
	}
	return snapshot, nil
}

// ListThreads lists the caller's threads, newest activity first.
func (c *Client) ListThreads(ctx context.Context, projectKey, state string) ([]Thread, error) {
	query := url.Values{}
	if projectKey != "" {
		query.Set("project_key", projectKey)
	}
	if state != "" {
		query.Set("state", state)
	}
	body, status, err := c.do(ctx, http.MethodGet, threadsRoute, query, nil)
	if err != nil {
		return nil, err
	}
	if status != http.StatusOK {
		return nil, &StatusError{Status: status, Body: string(body)}
	}
	var decoded struct {
		Threads []Thread `json:"threads"`
	}
	if err := json.Unmarshal(body, &decoded); err != nil {
		return nil, fmt.Errorf("Failed to decode the thread list: %w", err)
	}
	return decoded.Threads, nil
}

// UnreadThread is one thread the account reports as having new activity
// since this device last marked it seen.
type UnreadThread struct {
	ThreadID       string `json:"thread_id"`
	LastActivityAt string `json:"last_activity_at,omitempty"`
	SeenAt         string `json:"seen_at,omitempty"`
}

// Unread is the account's unread count and the threads that make it up for
// one device. A thread with no new activity since the device's seen point
// is not in the list.
type Unread struct {
	Count   int            `json:"count"`
	Threads []UnreadThread `json:"threads"`
}

// UnreadThreads asks the account which threads have new activity since this
// device last looked at them.
// GET /deca/v1/threads/unread with X-Star-Device-Id.
func (c *Client) UnreadThreads(ctx context.Context, deviceID string) (Unread, error) {
	path := threadsRoute + "/unread"
	client := c
	if strings.TrimSpace(deviceID) != "" {
		client = c.WithDeviceID(deviceID)
	}
	body, status, err := client.do(ctx, http.MethodGet, path, nil, nil)
	if err != nil {
		return Unread{}, err
	}
	if status == http.StatusNotFound || status == http.StatusMethodNotAllowed {
		return Unread{}, &RouteMissingError{Method: http.MethodGet, Path: path, Status: status}
	}
	if status != http.StatusOK {
		return Unread{}, &StatusError{Status: status, Body: string(body)}
	}
	var decoded Unread
	if err := json.Unmarshal(body, &decoded); err != nil {
		return Unread{}, fmt.Errorf("Failed to decode the unread list: %w", err)
	}
	if decoded.Count == 0 && len(decoded.Threads) > 0 {
		decoded.Count = len(decoded.Threads)
	}
	return decoded, nil
}

// MarkThreadSeen records that this device has read a thread up to seenAt.
// The account keeps the seen point per account and device, so another
// device's unread count is not cleared by this call.
// POST /deca/v1/threads/{id}/seen with X-Star-Device-Id and
// {"device_id": ..., "seen_at": ...}.
func (c *Client) MarkThreadSeen(ctx context.Context, deviceID, threadID, seenAt string) error {
	threadID = strings.TrimSpace(threadID)
	if threadID == "" {
		return errors.New("A thread id is needed to mark it seen")
	}
	deviceID = strings.TrimSpace(deviceID)
	if deviceID == "" {
		return errors.New("A device id is needed to mark a thread seen")
	}
	path := threadsRoute + "/" + url.PathEscape(threadID) + "/seen"
	payload := map[string]any{"device_id": deviceID}
	if strings.TrimSpace(seenAt) != "" {
		payload["seen_at"] = strings.TrimSpace(seenAt)
	}
	body, status, err := c.WithDeviceID(deviceID).do(ctx, http.MethodPost, path, nil, payload)
	if err != nil {
		return err
	}
	if status == http.StatusNotFound || status == http.StatusMethodNotAllowed {
		return &RouteMissingError{Method: http.MethodPost, Path: path, Status: status}
	}
	if status != http.StatusOK && status != http.StatusCreated && status != http.StatusNoContent {
		return &StatusError{Status: status, Body: string(body)}
	}
	return nil
}

// AppendEvents appends one batch. A stale sequence is a *StaleError and
// nothing is written.
func (c *Client) AppendEvents(ctx context.Context, threadID string, events []OutgoingEvent) (AppendResult, error) {
	body, status, err := c.do(ctx, http.MethodPost, threadsRoute+"/"+url.PathEscape(threadID)+"/events", nil, map[string]any{
		"events": events,
	})
	if err != nil {
		return AppendResult{}, err
	}
	switch status {
	case http.StatusOK:
		var result AppendResult
		if err := json.Unmarshal(body, &result); err != nil {
			return AppendResult{}, fmt.Errorf("Failed to decode the append result: %w", err)
		}
		return result, nil
	case http.StatusConflict:
		var conflict struct {
			Reason  string `json:"reason"`
			Current struct {
				LastSequence int64 `json:"last_sequence"`
			} `json:"current"`
		}
		if err := json.Unmarshal(body, &conflict); err != nil {
			return AppendResult{}, fmt.Errorf("Failed to decode the append conflict: %w", err)
		}
		if conflict.Reason != "stale" {
			return AppendResult{}, &StatusError{Status: status, Body: string(body)}
		}
		return AppendResult{}, &StaleError{LastSequence: conflict.Current.LastSequence}
	}
	return AppendResult{}, &StatusError{Status: status, Body: string(body)}
}

// RegisterRun registers a local run in a thread. Repeating the call with
// the same device id for the same active run updates that run instead of
// creating another one.
func (c *Client) RegisterRun(ctx context.Context, threadID, deviceID, machine, model string, leaseSeconds int) (RegisterRunResult, error) {
	payload := map[string]any{"device_id": deviceID}
	if machine != "" {
		payload["machine"] = machine
	}
	if model != "" {
		payload["model"] = model
	}
	if leaseSeconds > 0 {
		payload["lease_seconds"] = leaseSeconds
	}
	path := threadsRoute + "/" + url.PathEscape(threadID) + "/runs/register"
	body, status, err := c.do(ctx, http.MethodPost, path, nil, payload)
	if err != nil {
		return RegisterRunResult{}, err
	}
	if status != http.StatusOK && status != http.StatusCreated {
		return RegisterRunResult{}, &StatusError{Status: status, Body: string(body)}
	}
	var result RegisterRunResult
	if err := json.Unmarshal(body, &result); err != nil {
		return RegisterRunResult{}, fmt.Errorf("Failed to decode the registered run: %w", err)
	}
	return result, nil
}

// CreateRun inserts a run in one thread and returns its minted token.
func (c *Client) CreateRun(ctx context.Context, threadID, machine, model string) (RunMint, error) {
	body, status, err := c.do(ctx, http.MethodPost, threadsRoute+"/"+url.PathEscape(threadID)+"/runs", nil, map[string]any{
		"machine": machine,
		"model":   model,
	})
	if err != nil {
		return RunMint{}, err
	}
	if status != http.StatusCreated {
		return RunMint{}, &StatusError{Status: status, Body: string(body)}
	}
	var minted RunMint
	if err := json.Unmarshal(body, &minted); err != nil {
		return RunMint{}, fmt.Errorf("Failed to decode the new run: %w", err)
	}
	return minted, nil
}

// PatchRun changes a run's state.
func (c *Client) PatchRun(ctx context.Context, runID, state string) (Run, error) {
	body, status, err := c.do(ctx, http.MethodPatch, runsRoute+"/"+url.PathEscape(runID), nil, map[string]any{
		"state": state,
	})
	if err != nil {
		return Run{}, err
	}
	if status != http.StatusOK {
		return Run{}, &StatusError{Status: status, Body: string(body)}
	}
	var decoded struct {
		Run Run `json:"run"`
	}
	if err := json.Unmarshal(body, &decoded); err != nil {
		return Run{}, fmt.Errorf("Failed to decode the run: %w", err)
	}
	return decoded.Run, nil
}

// CreateHelperRun asks the account to add a helper run under a parent
// run: POST /deca/v1/runs/<parent_run_id>/helpers with {"name": name}.
// The deployed API has the DecaHelperRuns table but no such route yet, so
// a 404/405 is reported as ErrRouteMissing.
func (c *Client) CreateHelperRun(ctx context.Context, parentRunID, name string) (HelperRun, error) {
	path := runsRoute + "/" + url.PathEscape(parentRunID) + "/helpers"
	body, status, err := c.do(ctx, http.MethodPost, path, nil, map[string]any{
		"name": name,
	})
	if err != nil {
		return HelperRun{}, err
	}
	if status == http.StatusNotFound || status == http.StatusMethodNotAllowed {
		return HelperRun{}, &RouteMissingError{Method: http.MethodPost, Path: path, Status: status}
	}
	if status != http.StatusOK && status != http.StatusCreated {
		return HelperRun{}, &StatusError{Status: status, Body: string(body)}
	}
	var decoded struct {
		Helper HelperRun `json:"helper"`
	}
	if err := json.Unmarshal(body, &decoded); err != nil {
		return HelperRun{}, fmt.Errorf("Failed to decode the new helper run: %w", err)
	}
	return decoded.Helper, nil
}

// UpdateHelperRun asks the account to change a helper run's state:
// PATCH /deca/v1/helpers/<helper_id> with {"state": state}.
func (c *Client) UpdateHelperRun(ctx context.Context, helperID, state string) (HelperRun, error) {
	path := helpersRoute + "/" + url.PathEscape(helperID)
	body, status, err := c.do(ctx, http.MethodPatch, path, nil, map[string]any{
		"state": state,
	})
	if err != nil {
		return HelperRun{}, err
	}
	if status == http.StatusNotFound || status == http.StatusMethodNotAllowed {
		return HelperRun{}, &RouteMissingError{Method: http.MethodPatch, Path: path, Status: status}
	}
	if status != http.StatusOK {
		return HelperRun{}, &StatusError{Status: status, Body: string(body)}
	}
	var decoded struct {
		Helper HelperRun `json:"helper"`
	}
	if err := json.Unmarshal(body, &decoded); err != nil {
		return HelperRun{}, fmt.Errorf("Failed to decode the helper run: %w", err)
	}
	return decoded.Helper, nil
}

// ListHelperRuns asks the account for the helpers of one run:
// GET /deca/v1/runs/<parent_run_id>/helpers -> {"helpers": [...]}.
func (c *Client) ListHelperRuns(ctx context.Context, parentRunID string) ([]HelperRun, error) {
	path := runsRoute + "/" + url.PathEscape(parentRunID) + "/helpers"
	body, status, err := c.do(ctx, http.MethodGet, path, nil, nil)
	if err != nil {
		return nil, err
	}
	if status == http.StatusNotFound || status == http.StatusMethodNotAllowed {
		return nil, &RouteMissingError{Method: http.MethodGet, Path: path, Status: status}
	}
	if status != http.StatusOK {
		return nil, &StatusError{Status: status, Body: string(body)}
	}
	var decoded struct {
		Helpers []HelperRun `json:"helpers"`
	}
	if err := json.Unmarshal(body, &decoded); err != nil {
		return nil, fmt.Errorf("Failed to decode the helper run list: %w", err)
	}
	return decoded.Helpers, nil
}

// HeartbeatRun renews a run's lease: POST /deca/v1/runs/<run_id>/heartbeat
// with {"lease_seconds": n}. A 404/405 is reported as ErrRouteMissing so
// the writer can still record a fallback heartbeat event on older APIs.
func (c *Client) HeartbeatRun(ctx context.Context, runID string, leaseSeconds int) error {
	path := runsRoute + "/" + url.PathEscape(runID) + "/heartbeat"
	body, status, err := c.do(ctx, http.MethodPost, path, nil, map[string]any{
		"lease_seconds": leaseSeconds,
	})
	if err != nil {
		return err
	}
	if status == http.StatusNotFound || status == http.StatusMethodNotAllowed {
		return &RouteMissingError{Method: http.MethodPost, Path: path, Status: status}
	}
	if status != http.StatusOK && status != http.StatusNoContent && status != http.StatusCreated {
		return &StatusError{Status: status, Body: string(body)}
	}
	return nil
}

// ListRuns lists the caller's runs, newest first. A run token lists only
// its own thread's runs.
func (c *Client) ListRuns(ctx context.Context, state, machine string) ([]Run, error) {
	query := url.Values{}
	if state != "" {
		query.Set("state", state)
	}
	if machine != "" {
		query.Set("machine", machine)
	}
	body, status, err := c.do(ctx, http.MethodGet, runsRoute, query, nil)
	if err != nil {
		return nil, err
	}
	if status != http.StatusOK {
		return nil, &StatusError{Status: status, Body: string(body)}
	}
	var decoded struct {
		Runs []Run `json:"runs"`
	}
	if err := json.Unmarshal(body, &decoded); err != nil {
		return nil, fmt.Errorf("Failed to decode the run list: %w", err)
	}
	return decoded.Runs, nil
}
