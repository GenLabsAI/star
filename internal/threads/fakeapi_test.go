package threads

// fakeAPI is a test-only copy of the thread and run routes. It copies the
// rules of the real handlers in GenLabsAI/GenlabsAPI (branch
// freebuff/e9696b1f1f268113d8fbaeac): the same auth, the same 400s, the
// same 409 body for a stale sequence, event rows that are append-only and
// sequence numbers that never go backwards. The memory work did the same,
// so the Go client is checked against the contract, not against itself.

import (
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"
)

var fakeProjectKeyRe = regexp.MustCompile(`^[a-z0-9][a-z0-9._-]*(?:/[a-z0-9][a-z0-9._-]*){2,}$`)

type fakeCall struct {
	method   string
	path     string
	deviceID string
}

type fakeAPI struct {
	mu            sync.Mutex
	threads       map[string]Thread
	events        map[string][]Event
	runs          map[string]Run
	shares        map[string]Share
	history       map[string][]string
	secret        []byte
	auth          []string
	calls         []fakeCall
	registers     []bool
	withHeartbeat bool
	requests      int
	appends       int
	stales        int
	nextID        int
	session       string
	apiKey        string
	owner         string
}

func newFakeAPI(t *testing.T) *fakeAPI {
	t.Helper()
	return &fakeAPI{
		threads: map[string]Thread{},
		events:  map[string][]Event{},
		runs:    map[string]Run{},
		shares:  map[string]Share{},
		history: map[string][]string{},
		secret:  []byte("test-run-secret"),
		session: "sid-test",
		apiKey:  "key-test",
		owner:   "user@test",
	}
}

func (f *fakeAPI) start(t *testing.T) *Client {
	t.Helper()
	server := httptest.NewServer(f)
	t.Cleanup(server.Close)
	return NewClient(server.URL, f.session, "")
}

// ServeHTTP routes requests like the real blueprint does.
func (f *fakeAPI) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.requests++
	f.auth = append(f.auth, r.Header.Get("Authorization"))
	f.calls = append(f.calls, fakeCall{
		method:   r.Method,
		path:     r.URL.Path,
		deviceID: r.Header.Get(DeviceHeader),
	})

	identity, threadScope, ok := f.resolveIdentity(r)
	if !ok {
		writeJSON(w, http.StatusUnauthorized, map[string]any{"error": "Unauthorized"})
		return
	}

	path := r.URL.Path
	switch {
	case path == threadsRoute && r.Method == http.MethodPost:
		f.createThread(w, r, threadScope)
	case path == threadsRoute && r.Method == http.MethodGet:
		f.listThreads(w, r, threadScope)
	case strings.HasPrefix(path, threadsRoute+"/") && r.Method == http.MethodGet:
		f.getThread(w, r, identity, threadScope)
	case strings.HasPrefix(path, threadsRoute+"/") && strings.HasSuffix(path, "/events") && r.Method == http.MethodPost:
		f.appendEvents(w, r, threadScope)
	case strings.HasPrefix(path, threadsRoute+"/") && strings.HasSuffix(path, "/runs/register") && r.Method == http.MethodPost:
		f.registerRun(w, r, threadScope)
	case strings.HasPrefix(path, threadsRoute+"/") && strings.HasSuffix(path, "/runs") && r.Method == http.MethodPost:
		f.createRun(w, r, threadScope)
	case strings.HasPrefix(path, runsRoute+"/") && strings.HasSuffix(path, "/heartbeat") && r.Method == http.MethodPost:
		if !f.withHeartbeat {
			writeJSON(w, http.StatusNotFound, map[string]any{"error": "not found"})
			return
		}
		f.heartbeatRun(w, r, threadScope)
	case strings.HasPrefix(path, runsRoute+"/") && r.Method == http.MethodPatch:
		f.patchRun(w, r, threadScope)
	case path == runsRoute && r.Method == http.MethodGet:
		f.listRuns(w, r, identity, threadScope)
	case strings.HasPrefix(path, threadsRoute+"/") && strings.HasSuffix(path, "/share") && r.Method == http.MethodPut:
		f.putShare(w, r, threadScope)
	case strings.HasPrefix(path, threadsRoute+"/") && strings.HasSuffix(path, "/share") && r.Method == http.MethodDelete:
		f.deleteShare(w, r, threadScope)
	default:
		writeJSON(w, http.StatusNotFound, map[string]any{"error": "not found"})
	}
}

func (f *fakeAPI) hasUser(r *http.Request) bool {
	if cookie, err := r.Cookie("sessionid"); err == nil && cookie.Value == f.session {
		return true
	}
	bearer := strings.TrimPrefix(r.Header.Get("Authorization"), "Bearer ")
	return bearer != "" && bearer == f.apiKey
}

// resolveIdentity mirrors the real order: run token first, then cookie,
// then API key.
func (f *fakeAPI) resolveIdentity(r *http.Request) (string, string, bool) {
	bearer := strings.TrimPrefix(r.Header.Get("Authorization"), "Bearer ")
	if strings.HasPrefix(bearer, RunTokenPrefix) {
		threadID, ok := f.verifyRunToken(bearer)
		if !ok {
			return "", "", false
		}
		return f.owner, threadID, true
	}
	if f.hasUser(r) {
		return f.owner, "", true
	}
	return "", "", false
}

func (f *fakeAPI) sign(threadID string) string {
	mac := hmac.New(sha256.New, f.secret)
	mac.Write([]byte(threadID))
	return hex.EncodeToString(mac.Sum(nil))
}

func (f *fakeAPI) verifyRunToken(token string) (string, bool) {
	rest := strings.TrimPrefix(token, RunTokenPrefix)
	threadID, signature, ok := strings.Cut(rest, ".")
	if !ok || threadID == "" {
		return "", false
	}
	return threadID, hmac.Equal([]byte(f.sign(threadID)), []byte(signature))
}

func (f *fakeAPI) threadFor(path string) (string, string) {
	rest := strings.TrimPrefix(path, threadsRoute+"/")
	threadID, tail, _ := strings.Cut(rest, "/")
	return threadID, tail
}

// ownedThread reports a thread the caller may touch, applying the run
// token's one-thread scope.
func (f *fakeAPI) ownedThread(w http.ResponseWriter, threadID, scope string) (Thread, bool) {
	if scope != "" && scope != threadID {
		writeJSON(w, http.StatusForbidden, map[string]any{"error": "Forbidden"})
		return Thread{}, false
	}
	thread, ok := f.threads[threadID]
	if !ok {
		writeJSON(w, http.StatusNotFound, map[string]any{"error": "not found"})
		return Thread{}, false
	}
	return thread, true
}

func (f *fakeAPI) createThread(w http.ResponseWriter, r *http.Request, scope string) {
	if scope != "" {
		writeJSON(w, http.StatusForbidden, map[string]any{"error": "Forbidden"})
		return
	}
	var body map[string]any
	if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]any{"error": "JSON body required"})
		return
	}
	projectKey, _ := body["project_key"].(string)
	if !fakeProjectKeyRe.MatchString(projectKey) {
		writeJSON(w, http.StatusBadRequest, map[string]any{"error": "project_key must look like github.com/owner/name"})
		return
	}
	source := "local"
	if raw, ok := body["source"].(string); ok {
		source = strings.ToLower(strings.TrimSpace(raw))
	}
	if source != "local" && source != "cloud" {
		writeJSON(w, http.StatusBadRequest, map[string]any{"error": "source must be 'local' or 'cloud'"})
		return
	}
	title, _ := body["title"].(string)
	f.nextID++
	now := time.Now().UTC().Format(time.RFC3339Nano)
	thread := Thread{
		ID:          fmt.Sprintf("thread-%d", f.nextID),
		ProjectKey:  projectKey,
		Source:      source,
		Title:       title,
		State:       "active",
		CreatedAt:   now,
		UpdatedAt:   now,
		LastEventAt: now,
	}
	f.threads[thread.ID] = thread
	writeJSON(w, http.StatusCreated, map[string]any{"thread": thread})
}

func (f *fakeAPI) listThreads(w http.ResponseWriter, r *http.Request, scope string) {
	if scope != "" {
		writeJSON(w, http.StatusForbidden, map[string]any{"error": "Forbidden"})
		return
	}
	projectKey := r.URL.Query().Get("project_key")
	state := r.URL.Query().Get("state")
	var threads []Thread
	for _, thread := range f.threads {
		if projectKey != "" && thread.ProjectKey != projectKey {
			continue
		}
		if state != "" && thread.State != state {
			continue
		}
		threads = append(threads, thread)
	}
	sort.Slice(threads, func(i, j int) bool { return threads[i].ID < threads[j].ID })
	writeJSON(w, http.StatusOK, map[string]any{"threads": threads})
}

func (f *fakeAPI) getThread(w http.ResponseWriter, r *http.Request, identity, scope string) {
	threadID, tail := f.threadFor(r.URL.Path)
	if tail != "" {
		writeJSON(w, http.StatusNotFound, map[string]any{"error": "not found"})
		return
	}
	thread, ok := f.ownedThread(w, threadID, scope)
	if !ok {
		return
	}
	limit := 100
	if raw := r.URL.Query().Get("events"); raw != "" {
		parsed, err := strconv.Atoi(raw)
		if err != nil || parsed < 1 || parsed > 500 {
			writeJSON(w, http.StatusBadRequest, map[string]any{"error": "events must be a number from 1 to 500"})
			return
		}
		limit = parsed
	}
	events := append([]Event{}, f.events[threadID]...)
	if len(events) > limit {
		events = events[len(events)-limit:]
	}
	runs := []Run{}
	for _, run := range f.runs {
		if run.ThreadID == threadID {
			runs = append(runs, run)
		}
	}
	last := int64(0)
	if len(events) > 0 {
		last = events[len(events)-1].Sequence
	}
	_ = identity
	writeJSON(w, http.StatusOK, map[string]any{
		"thread":        thread,
		"runs":          runs,
		"events":        events,
		"last_sequence": last,
	})
}

func (f *fakeAPI) appendEvents(w http.ResponseWriter, r *http.Request, scope string) {
	threadID, tail := f.threadFor(r.URL.Path)
	if tail != "events" {
		writeJSON(w, http.StatusNotFound, map[string]any{"error": "not found"})
		return
	}
	if _, ok := f.ownedThread(w, threadID, scope); !ok {
		return
	}
	var body struct {
		Events []map[string]any `json:"events"`
	}
	if err := json.NewDecoder(r.Body).Decode(&body); err != nil || len(body.Events) == 0 {
		writeJSON(w, http.StatusBadRequest, map[string]any{"error": "events must be a non-empty list"})
		return
	}
	if len(body.Events) > 500 {
		writeJSON(w, http.StatusBadRequest, map[string]any{"error": "at most 500 events per batch"})
		return
	}

	existing := f.events[threadID]
	last := int64(0)
	if len(existing) > 0 {
		last = existing[len(existing)-1].Sequence
	}
	previous := int64(0)
	batch := make([]Event, 0, len(body.Events))
	for _, raw := range body.Events {
		sequence, ok := toSequence(raw["sequence"])
		if !ok {
			writeJSON(w, http.StatusBadRequest, map[string]any{"error": "sequence must be an integer of at least 1"})
			return
		}
		if sequence <= previous {
			writeJSON(w, http.StatusBadRequest, map[string]any{"error": "sequences in one batch must go up"})
			return
		}
		previous = sequence
		kind, _ := raw["kind"].(string)
		if kind == "" || len(kind) > 64 {
			writeJSON(w, http.StatusBadRequest, map[string]any{"error": "kind must be a string of 1 to 64 characters"})
			return
		}
		payload, ok := raw["payload"].(map[string]any)
		if !ok {
			writeJSON(w, http.StatusBadRequest, map[string]any{"error": "payload must be a JSON object"})
			return
		}
		encoded, _ := json.Marshal(payload)
		batch = append(batch, Event{
			ID:        int64(len(existing) + len(batch) + 1),
			ThreadID:  threadID,
			Sequence:  sequence,
			Kind:      kind,
			Payload:   encoded,
			CreatedAt: time.Now().UTC().Format(time.RFC3339Nano),
		})
		if sequence <= last {
			// A stale batch writes nothing at all.
			f.stales++
			writeJSON(w, http.StatusConflict, map[string]any{
				"reason":  "stale",
				"current": map[string]any{"last_sequence": last},
			})
			return
		}
	}
	f.appends++
	f.events[threadID] = append(existing, batch...)
	writeJSON(w, http.StatusOK, map[string]any{
		"appended":      len(batch),
		"last_sequence": previous,
	})
}

func toSequence(value any) (int64, bool) {
	switch v := value.(type) {
	case float64:
		if v < 1 || v != float64(int64(v)) {
			return 0, false
		}
		return int64(v), true
	case string:
		parsed, err := strconv.ParseInt(strings.TrimSpace(v), 10, 64)
		if err != nil || parsed < 1 {
			return 0, false
		}
		return parsed, true
	}
	return 0, false
}

func (f *fakeAPI) registerRun(w http.ResponseWriter, r *http.Request, scope string) {
	threadID, tail := f.threadFor(r.URL.Path)
	if tail != "runs/register" {
		writeJSON(w, http.StatusNotFound, map[string]any{"error": "not found"})
		return
	}
	if scope != "" {
		writeJSON(w, http.StatusForbidden, map[string]any{"error": "Forbidden"})
		return
	}
	if _, ok := f.ownedThread(w, threadID, ""); !ok {
		return
	}
	var body struct {
		DeviceID     string `json:"device_id"`
		Machine      string `json:"machine"`
		Model        string `json:"model"`
		LeaseSeconds int    `json:"lease_seconds"`
	}
	if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]any{"error": "JSON body required"})
		return
	}
	deviceID := strings.TrimSpace(body.DeviceID)
	if deviceID == "" || len(deviceID) > 200 {
		writeJSON(w, http.StatusBadRequest, map[string]any{"error": "device_id must be 1 to 200 characters"})
		return
	}
	lease := body.LeaseSeconds
	if lease == 0 {
		lease = 60
	}
	if lease < 1 || lease > 86400 {
		writeJSON(w, http.StatusBadRequest, map[string]any{"error": "lease_seconds must be between 1 and 86400"})
		return
	}
	now := time.Now().UTC()
	nowText := now.Format(time.RFC3339Nano)
	var active *Run
	for _, run := range f.runs {
		if run.ThreadID != threadID {
			continue
		}
		switch run.State {
		case RunCreated, RunRunning, RunWaiting:
			candidate := run
			if active == nil {
				active = &candidate
			}
		}
	}
	if active != nil {
		if active.DeviceID != deviceID {
			writeJSON(w, http.StatusConflict, map[string]any{
				"error":         "another run is active in this thread",
				"code":          "run_active",
				"active_run_id": active.ID,
			})
			return
		}
		run := *active
		if body.Machine != "" {
			run.Machine = body.Machine
		}
		if body.Model != "" {
			run.Model = body.Model
		}
		run.Local = true
		run.LeaseSeconds = lease
		run.LastHeartbeatAt = nowText
		run.LeaseExpiresAt = now.Add(time.Duration(lease) * time.Second).Format(time.RFC3339Nano)
		f.runs[run.ID] = run
		f.registers = append(f.registers, false)
		writeJSON(w, http.StatusOK, map[string]any{"run": run, "created": false})
		return
	}
	f.nextID++
	run := Run{
		ID:              fmt.Sprintf("run-%d", f.nextID),
		ThreadID:        threadID,
		Machine:         body.Machine,
		Model:           body.Model,
		State:           RunRunning,
		StartedAt:       nowText,
		DeviceID:        deviceID,
		Local:           true,
		LastHeartbeatAt: nowText,
		LeaseExpiresAt:  now.Add(time.Duration(lease) * time.Second).Format(time.RFC3339Nano),
		LeaseSeconds:    lease,
	}
	f.runs[run.ID] = run
	f.history[run.ID] = []string{RunRunning}
	f.registers = append(f.registers, true)
	writeJSON(w, http.StatusCreated, map[string]any{"run": run, "created": true})
}

func (f *fakeAPI) heartbeatRun(w http.ResponseWriter, r *http.Request, _ string) {
	runID := strings.TrimSuffix(strings.TrimPrefix(r.URL.Path, runsRoute+"/"), "/heartbeat")
	run, ok := f.runs[runID]
	if !ok {
		writeJSON(w, http.StatusNotFound, map[string]any{"error": "not found"})
		return
	}
	if run.Local && r.Header.Get(DeviceHeader) != run.DeviceID {
		writeJSON(w, http.StatusForbidden, map[string]any{
			"error": "This run is local and only the device that started it can control it",
			"code":  "local_run_read_only",
		})
		return
	}
	var body struct {
		LeaseSeconds int `json:"lease_seconds"`
	}
	_ = json.NewDecoder(r.Body).Decode(&body)
	lease := body.LeaseSeconds
	if lease == 0 {
		lease = 60
	}
	if lease < 1 || lease > 86400 {
		writeJSON(w, http.StatusBadRequest, map[string]any{"error": "lease_seconds must be between 1 and 86400"})
		return
	}
	now := time.Now().UTC()
	run.LeaseSeconds = lease
	run.LastHeartbeatAt = now.Format(time.RFC3339Nano)
	run.LeaseExpiresAt = now.Add(time.Duration(lease) * time.Second).Format(time.RFC3339Nano)
	f.runs[runID] = run
	writeJSON(w, http.StatusOK, map[string]any{"run": run})
}

func (f *fakeAPI) createRun(w http.ResponseWriter, r *http.Request, scope string) {
	threadID, tail := f.threadFor(r.URL.Path)
	if tail != "runs" {
		writeJSON(w, http.StatusNotFound, map[string]any{"error": "not found"})
		return
	}
	if scope != "" {
		writeJSON(w, http.StatusForbidden, map[string]any{"error": "Forbidden"})
		return
	}
	if _, ok := f.ownedThread(w, threadID, ""); !ok {
		return
	}
	var body map[string]any
	_ = json.NewDecoder(r.Body).Decode(&body)
	machine, _ := body["machine"].(string)
	model, _ := body["model"].(string)
	f.nextID++
	run := Run{
		ID:        fmt.Sprintf("run-%d", f.nextID),
		ThreadID:  threadID,
		Machine:   machine,
		Model:     model,
		State:     RunCreated,
		StartedAt: time.Now().UTC().Format(time.RFC3339Nano),
	}
	f.runs[run.ID] = run
	f.history[run.ID] = []string{RunCreated}
	writeJSON(w, http.StatusCreated, map[string]any{
		"run":            run,
		"run_token":      RunTokenPrefix + threadID + "." + f.sign(threadID),
		"run_expires_at": "2027-01-01T00:00:00+00:00",
	})
}

func (f *fakeAPI) patchRun(w http.ResponseWriter, r *http.Request, scope string) {
	runID := strings.TrimPrefix(r.URL.Path, runsRoute+"/")
	run, ok := f.runs[runID]
	if !ok {
		writeJSON(w, http.StatusNotFound, map[string]any{"error": "not found"})
		return
	}
	if run.Local && r.Header.Get(DeviceHeader) != run.DeviceID {
		writeJSON(w, http.StatusForbidden, map[string]any{
			"error": "This run is local and only the device that started it can control it",
			"code":  "local_run_read_only",
		})
		return
	}
	if scope != "" && scope != run.ThreadID {
		writeJSON(w, http.StatusForbidden, map[string]any{"error": "Forbidden"})
		return
	}
	var body map[string]any
	if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]any{"error": "JSON body required"})
		return
	}
	state, _ := body["state"].(string)
	switch state {
	case RunCreated, RunRunning, RunWaiting, RunDone, RunFailed, RunStopped:
	default:
		writeJSON(w, http.StatusBadRequest, map[string]any{"error": "state must be one of the run states"})
		return
	}
	run.State = state
	switch state {
	case RunDone, RunFailed, RunStopped:
		if run.EndedAt == "" {
			run.EndedAt = time.Now().UTC().Format(time.RFC3339Nano)
		}
	default:
		run.EndedAt = ""
	}
	f.runs[runID] = run
	f.history[runID] = append(f.history[runID], state)
	writeJSON(w, http.StatusOK, map[string]any{"run": run})
}

func (f *fakeAPI) listRuns(w http.ResponseWriter, r *http.Request, identity, scope string) {
	state := r.URL.Query().Get("state")
	machine := r.URL.Query().Get("machine")
	runs := []Run{}
	for _, run := range f.runs {
		if scope != "" && run.ThreadID != scope {
			continue
		}
		if state != "" && run.State != state {
			continue
		}
		if machine != "" && run.Machine != machine {
			continue
		}
		runs = append(runs, run)
	}
	sort.Slice(runs, func(i, j int) bool { return runs[i].ID < runs[j].ID })
	_ = identity
	writeJSON(w, http.StatusOK, map[string]any{"runs": runs})
}

func (f *fakeAPI) putShare(w http.ResponseWriter, r *http.Request, scope string) {
	threadID, tail := f.threadFor(r.URL.Path)
	if tail != "share" {
		writeJSON(w, http.StatusNotFound, map[string]any{"error": "not found"})
		return
	}
	if scope != "" {
		writeJSON(w, http.StatusForbidden, map[string]any{"error": "Forbidden"})
		return
	}
	if _, ok := f.ownedThread(w, threadID, ""); !ok {
		return
	}
	var body struct {
		Role string `json:"role"`
	}
	_ = json.NewDecoder(r.Body).Decode(&body)
	role := strings.ToLower(strings.TrimSpace(body.Role))
	if role == "" {
		role = ShareRoleView
	}
	if !ValidShareRole(role) {
		writeJSON(w, http.StatusBadRequest, map[string]any{"error": "role must be one of: view, comment, prompt"})
		return
	}
	share, ok := f.shares[threadID]
	if !ok {
		f.nextID++
		token := fmt.Sprintf("share-token-%04d", f.nextID)
		share = Share{
			ThreadID:  threadID,
			Token:     token,
			Role:      role,
			URL:       "http://api.test/deca/v1/shared/threads/" + token,
			CreatedAt: "2026-12-09T00:00:00+00:00",
		}
	}
	share.Role = role
	f.shares[threadID] = share
	writeJSON(w, http.StatusOK, map[string]any{"share": share})
}

func (f *fakeAPI) deleteShare(w http.ResponseWriter, r *http.Request, scope string) {
	threadID, tail := f.threadFor(r.URL.Path)
	if tail != "share" {
		writeJSON(w, http.StatusNotFound, map[string]any{"error": "not found"})
		return
	}
	if scope != "" {
		writeJSON(w, http.StatusForbidden, map[string]any{"error": "Forbidden"})
		return
	}
	if _, ok := f.ownedThread(w, threadID, ""); !ok {
		return
	}
	_, existed := f.shares[threadID]
	delete(f.shares, threadID)
	writeJSON(w, http.StatusOK, map[string]any{"revoked": existed})
}

func writeJSON(w http.ResponseWriter, status int, payload any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(payload)
}
