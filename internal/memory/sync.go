package memory

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/charmbracelet/crush/internal/config"
	"github.com/charmbracelet/crush/internal/knowledge"
)

// DefaultAPIBaseURL is the GenLabs API that serves account memory. It is
// the same host the cloud runner uses.
const DefaultAPIBaseURL = "https://api.genlabs.dev"

// MaxRemoteBody is the largest note body the account API accepts.
const MaxRemoteBody = 256 << 10

// Identity is who and which project a workspace's memory belongs to.
// It is resolved once and shared by the tool, the prompt index, the
// extractor and the /memory dialog.
type Identity struct {
	// ProjectKey is github.com/owner/name (lowercased), or a local:<hash>
	// key when the folder has no git remote.
	ProjectKey string `json:"project_key"`
	// MachineOnly is true when there is no remote, so notes never sync.
	MachineOnly bool `json:"machine_only"`
	// SignedIn reports whether an account credential was found.
	SignedIn bool `json:"signed_in"`
	// Token is the account credential. It is never serialized.
	Token string `json:"-"`
	// APIBase is the account API root.
	APIBase string `json:"-"`
}

// ResolveIdentity resolves the account and project identity for a
// workspace directory.
func ResolveIdentity(projectDir string) Identity {
	base := strings.TrimSpace(os.Getenv("DECA_AGENT_API_BASE_URL"))
	if base == "" {
		base = DefaultAPIBaseURL
	}
	identity := Identity{
		ProjectKey: projectKeyForDir(projectDir),
		SignedIn:   false,
		Token:      accountToken(),
		APIBase:    strings.TrimRight(base, "/"),
	}
	if strings.HasPrefix(identity.ProjectKey, "local:") {
		identity.MachineOnly = true
	}
	identity.SignedIn = identity.Token != ""
	return identity
}

// accountToken returns the same credentials Star's cloud calls accept:
// an explicit session id, the one saved by `star login`, or an API key.
func accountToken() string {
	if sid := strings.TrimSpace(os.Getenv("DECA_SESSION_ID")); sid != "" {
		return sid
	}
	if cfg := config.GlobalConfig(); cfg != "" {
		path := filepath.Join(filepath.Dir(cfg), "deca-session.json")
		if data, err := os.ReadFile(path); err == nil {
			var stored struct {
				SessionID string `json:"session_id"`
			}
			if json.Unmarshal(data, &stored) == nil {
				if sid := strings.TrimSpace(stored.SessionID); sid != "" {
					return sid
				}
			}
		}
	}
	return strings.TrimSpace(os.Getenv("DECA_API_KEY"))
}

// projectKeyForDir returns github.com/owner/name from the folder's git
// origin, or a machine-only local:<hash> key when there is no remote.
func projectKeyForDir(dir string) string {
	if key := gitRemoteProjectKey(dir); key != "" {
		return key
	}
	abs := dir
	if resolved, err := filepath.Abs(dir); err == nil {
		abs = resolved
	}
	sum := sha256.Sum256([]byte(abs))
	return "local:" + hex.EncodeToString(sum[:8])
}

func gitRemoteProjectKey(dir string) string {
	if strings.TrimSpace(dir) == "" {
		return ""
	}
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, "git", "-C", dir, "remote", "get-url", "origin")
	cmd.Env = append(cmd.Environ(), "GIT_TERMINAL_PROMPT=0")
	out, err := cmd.Output()
	if err != nil {
		return ""
	}
	return ParseProjectKey(string(out))
}

// ParseProjectKey normalises a git remote URL to host/owner/name,
// lowercased, with any credentials and .git suffix removed.
func ParseProjectKey(raw string) string {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return ""
	}
	// scp-like syntax: git@github.com:owner/repo.git
	if !strings.Contains(raw, "://") && !strings.HasPrefix(raw, "/") {
		if at := strings.LastIndex(raw, "@"); at >= 0 {
			raw = raw[at+1:]
		}
		if colon := strings.Index(raw, ":"); colon > 0 {
			host := raw[:colon]
			rest := strings.Trim(raw[colon+1:], "/")
			parts := strings.Split(rest, "/")
			if len(parts) >= 2 {
				return normalizeProjectKey(host, parts[0], parts[1])
			}
			return ""
		}
	}
	u, err := url.Parse(raw)
	if err != nil || u.Hostname() == "" {
		return ""
	}
	parts := strings.Split(strings.Trim(u.Path, "/"), "/")
	if len(parts) < 2 {
		return ""
	}
	return normalizeProjectKey(u.Hostname(), parts[0], parts[1])
}

func normalizeProjectKey(host, owner, name string) string {
	owner = strings.ToLower(strings.TrimSpace(owner))
	name = strings.ToLower(strings.TrimSuffix(strings.TrimSpace(name), ".git"))
	host = strings.ToLower(strings.TrimSpace(host))
	if host == "" || owner == "" || name == "" {
		return ""
	}
	return host + "/" + owner + "/" + name
}

// RemoteNote is one note returned by the account API.
type RemoteNote struct {
	Name      string    `json:"name"`
	Scope     Scope     `json:"scope"`
	Body      string    `json:"body"`
	Version   int       `json:"version"`
	UpdatedAt time.Time `json:"updated_at"`
}

// ConflictError is a 409 from the account API: the note already exists or
// its version moved on. Current holds what the account has now.
type ConflictError struct {
	Reason  string
	Current *ConflictCurrent
}

type ConflictCurrent struct {
	Body    string `json:"body"`
	Version int    `json:"version"`
}

func (e *ConflictError) Error() string {
	if e.Current != nil {
		return fmt.Sprintf("account memory conflict (%s): current version %d", e.Reason, e.Current.Version)
	}
	return "account memory conflict (" + e.Reason + ")"
}

// ErrRemoteNotFound is returned by Delete when the note is already gone.
var ErrRemoteNotFound = errors.New("memory note not found on account")

// RemoteClient talks to the three account memory routes.
type RemoteClient struct {
	BaseURL    string
	Token      string
	HTTPClient *http.Client

	maxAttempts int
	retryBase   time.Duration
	retryMax    time.Duration
}

// NewRemoteClient builds a client for the account API.
func NewRemoteClient(baseURL, token string) *RemoteClient {
	if strings.TrimSpace(baseURL) == "" {
		baseURL = DefaultAPIBaseURL
	}
	return &RemoteClient{
		BaseURL:     strings.TrimRight(baseURL, "/"),
		Token:       token,
		HTTPClient:  &http.Client{Timeout: 30 * time.Second},
		maxAttempts: 16,
		retryBase:   time.Second,
		retryMax:    30 * time.Second,
	}
}

type remoteResponse struct {
	status int
	body   []byte
}

func (c *RemoteClient) do(ctx context.Context, method, path string, payload any) (remoteResponse, error) {
	var encoded []byte
	if payload != nil {
		data, err := json.Marshal(payload)
		if err != nil {
			return remoteResponse{}, fmt.Errorf("Failed to encode memory request: %w", err)
		}
		encoded = data
	}
	client := c.HTTPClient
	if client == nil {
		client = &http.Client{Timeout: 30 * time.Second}
	}
	attempts := c.maxAttempts
	if attempts <= 0 {
		attempts = 1
	}
	base := c.retryBase
	if base <= 0 {
		base = time.Second
	}
	maxDelay := c.retryMax
	if maxDelay <= 0 {
		maxDelay = 30 * time.Second
	}
	delay := base
	for attempt := 1; ; attempt++ {
		var body io.Reader
		if encoded != nil {
			body = strings.NewReader(string(encoded))
		}
		req, err := http.NewRequestWithContext(ctx, method, c.BaseURL+path, body)
		if err != nil {
			return remoteResponse{}, fmt.Errorf("Failed to build memory request: %w", err)
		}
		if encoded != nil {
			req.Header.Set("Content-Type", "application/json")
		}
		if c.Token != "" {
			req.Header.Set("Authorization", "Bearer "+c.Token)
		}
		req.Header.Set("User-Agent", "star-memory")
		resp, err := client.Do(req)
		if err != nil {
			if ctx.Err() != nil {
				return remoteResponse{}, ctx.Err()
			}
			if attempt >= attempts {
				return remoteResponse{}, fmt.Errorf("Memory request failed after %d attempts: %w", attempt, err)
			}
			if !sleepContext(ctx, delay) {
				return remoteResponse{}, ctx.Err()
			}
			delay = nextDelay(delay, maxDelay)
			continue
		}
		data, readErr := io.ReadAll(io.LimitReader(resp.Body, 8<<20))
		_ = resp.Body.Close()
		if readErr != nil {
			if ctx.Err() != nil {
				return remoteResponse{}, ctx.Err()
			}
			if attempt >= attempts {
				return remoteResponse{}, fmt.Errorf("Failed to read memory response: %w", readErr)
			}
			if !sleepContext(ctx, delay) {
				return remoteResponse{}, ctx.Err()
			}
			delay = nextDelay(delay, maxDelay)
			continue
		}
		if (resp.StatusCode == http.StatusTooManyRequests || resp.StatusCode >= 500) && attempt < attempts {
			if !sleepContext(ctx, delay) {
				return remoteResponse{}, ctx.Err()
			}
			delay = nextDelay(delay, maxDelay)
			continue
		}
		return remoteResponse{status: resp.StatusCode, body: data}, nil
	}
}

func sleepContext(ctx context.Context, d time.Duration) bool {
	t := time.NewTimer(d)
	defer t.Stop()
	select {
	case <-ctx.Done():
		return false
	case <-t.C:
		return true
	}
}

func nextDelay(d, maxDelay time.Duration) time.Duration {
	d *= 2
	if d > maxDelay {
		return maxDelay
	}
	return d
}

// Export returns every note for this project, plus global notes when
// includeGlobal is set.
func (c *RemoteClient) Export(ctx context.Context, projectKey string, includeGlobal bool) ([]RemoteNote, error) {
	q := url.Values{}
	q.Set("project_key", projectKey)
	if includeGlobal {
		q.Set("include_global", "true")
	}
	resp, err := c.do(ctx, http.MethodGet, "/deca/v1/memory/export?"+q.Encode(), nil)
	if err != nil {
		return nil, err
	}
	if resp.status != http.StatusOK {
		return nil, fmt.Errorf("Memory export failed: HTTP %d: %s", resp.status, truncateText(string(resp.body), 200))
	}
	var out struct {
		Notes []RemoteNote `json:"notes"`
	}
	if err := json.Unmarshal(resp.body, &out); err != nil {
		return nil, fmt.Errorf("Failed to decode memory export: %w", err)
	}
	for i := range out.Notes {
		if out.Notes[i].Scope == "" {
			out.Notes[i].Scope = ScopeRepo
		}
	}
	return out.Notes, nil
}

// NoteAt returns the account's current copy of one note. A conflict
// response carries a body and a version but no time, so this is how the
// conflict rule learns which side is newer.
func (c *RemoteClient) NoteAt(ctx context.Context, projectKey string, scope Scope, name string) (RemoteNote, bool, error) {
	notes, err := c.Export(ctx, projectKey, true)
	if err != nil {
		return RemoteNote{}, false, err
	}
	for _, note := range notes {
		if note.Scope == scope && note.Name == name {
			return note, true, nil
		}
	}
	return RemoteNote{}, false, nil
}

// PutResult is the version and time returned by a successful write.
type PutResult struct {
	Name      string    `json:"name"`
	Version   int       `json:"version"`
	UpdatedAt time.Time `json:"updated_at"`
}

// Put writes one note. mode is "create" or "replace"; replace needs a
// positive baseVersion.
func (c *RemoteClient) Put(ctx context.Context, name string, scope Scope, projectKey, body, mode string, baseVersion int) (PutResult, error) {
	payload := map[string]any{
		"scope":       string(scope),
		"project_key": projectKey,
		"body":        body,
		"mode":        mode,
	}
	if scope == ScopeGlobal {
		payload["project_key"] = ""
	}
	if mode == "replace" {
		payload["base_version"] = baseVersion
	}
	resp, err := c.do(ctx, http.MethodPut, "/deca/v1/memory/"+url.PathEscape(name), payload)
	if err != nil {
		return PutResult{}, err
	}
	switch resp.status {
	case http.StatusOK:
		var out PutResult
		if err := json.Unmarshal(resp.body, &out); err != nil {
			return PutResult{}, fmt.Errorf("Failed to decode memory write: %w", err)
		}
		return out, nil
	case http.StatusConflict:
		var conflict struct {
			Reason  string           `json:"reason"`
			Current *ConflictCurrent `json:"current"`
		}
		_ = json.Unmarshal(resp.body, &conflict)
		return PutResult{}, &ConflictError{Reason: conflict.Reason, Current: conflict.Current}
	default:
		return PutResult{}, fmt.Errorf("Memory write failed: HTTP %d: %s", resp.status, truncateText(string(resp.body), 200))
	}
}

// Delete removes one note at an expected version. A missing note returns
// ErrRemoteNotFound.
func (c *RemoteClient) Delete(ctx context.Context, name string, scope Scope, projectKey string, baseVersion int) error {
	q := url.Values{}
	q.Set("scope", string(scope))
	q.Set("project_key", projectKey)
	if scope == ScopeGlobal {
		q.Set("project_key", "")
	}
	q.Set("base_version", fmt.Sprint(baseVersion))
	resp, err := c.do(ctx, http.MethodDelete, "/deca/v1/memory/"+url.PathEscape(name)+"?"+q.Encode(), nil)
	if err != nil {
		return err
	}
	switch resp.status {
	case http.StatusOK:
		return nil
	case http.StatusNotFound:
		return ErrRemoteNotFound
	case http.StatusConflict:
		var conflict struct {
			Reason  string           `json:"reason"`
			Current *ConflictCurrent `json:"current"`
		}
		_ = json.Unmarshal(resp.body, &conflict)
		return &ConflictError{Reason: conflict.Reason, Current: conflict.Current}
	default:
		return fmt.Errorf("Memory delete failed: HTTP %d: %s", resp.status, truncateText(string(resp.body), 200))
	}
}

func truncateText(s string, max int) string {
	if len(s) <= max {
		return s
	}
	return s[:max] + "..."
}

// noteState records the account version the local cache holds.
type noteState struct {
	Version   int       `json:"version"`
	BodyHash  string    `json:"body_hash"`
	UpdatedAt time.Time `json:"updated_at,omitempty"`
}

// pendingOp is a write that could not reach the account yet.
type pendingOp struct {
	Kind        string    `json:"kind"` // create, replace, forget
	Scope       Scope     `json:"scope"`
	Name        string    `json:"name"`
	Body        string    `json:"body,omitempty"`
	Mode        string    `json:"mode,omitempty"`
	BaseVersion int       `json:"base_version,omitempty"`
	WrittenAt   time.Time `json:"written_at,omitempty"`
}

type syncState struct {
	Notes     map[string]noteState `json:"notes"`
	Pending   []pendingOp          `json:"pending,omitempty"`
	Conflicts []string             `json:"conflicts,omitempty"`
	Uploaded  bool                 `json:"uploaded,omitempty"`
	Status    string               `json:"status,omitempty"`
}

// SyncResult reports what a sync pass did.
type SyncResult struct {
	Uploaded   int
	Already    int
	Refreshed  int
	Pending    int
	Conflicts  int
	Status     string
	MachineKey bool
}

// Syncer keeps the local disk cache in step with the account.
type Syncer struct {
	stores    *Stores
	identity  Identity
	remote    *RemoteClient
	statePath string
	mu        *sync.Mutex
	state     syncState
	now       func() time.Time
}

// State locks are shared per path across Stores instances in this
// process, because the coordinator, extractor and /memory dialog each
// hold a Stores over the same workspace.
var stateLocks sync.Map

func lockForPath(path string) *sync.Mutex {
	mu, _ := stateLocks.LoadOrStore(path, &sync.Mutex{})
	return mu.(*sync.Mutex)
}

func noteKey(scope Scope, name string) string {
	return string(scope) + "/" + name
}

func hashBody(body string) string {
	sum := sha256.Sum256([]byte(strings.TrimRight(body, "\n")))
	return hex.EncodeToString(sum[:])
}

func newSyncer(stores *Stores, identity Identity, remote *RemoteClient, statePath string) *Syncer {
	s := &Syncer{
		stores:    stores,
		identity:  identity,
		remote:    remote,
		statePath: statePath,
		mu:        lockForPath(statePath),
		now:       time.Now,
	}
	s.state = loadSyncState(statePath)
	return s
}

func loadSyncState(path string) syncState {
	state := syncState{Notes: map[string]noteState{}}
	data, err := os.ReadFile(path)
	if err != nil {
		return state
	}
	_ = json.Unmarshal(data, &state)
	if state.Notes == nil {
		state.Notes = map[string]noteState{}
	}
	return state
}

func (s *Syncer) saveLocked() {
	if err := os.MkdirAll(filepath.Dir(s.statePath), 0o755); err != nil {
		slog.Warn("Failed to create memory sync state directory", "error", err)
		return
	}
	data, err := json.MarshalIndent(s.state, "", "  ")
	if err != nil {
		slog.Warn("Failed to encode memory sync state", "error", err)
		return
	}
	tmp := s.statePath + ".tmp"
	if err := os.WriteFile(tmp, append(data, '\n'), 0o600); err != nil {
		slog.Warn("Failed to write memory sync state", "error", err)
		return
	}
	if err := os.Rename(tmp, s.statePath); err != nil {
		_ = os.Remove(tmp)
		slog.Warn("Failed to save memory sync state", "error", err)
	}
}

func (s *Syncer) addConflictLocked(msg string) {
	for _, c := range s.state.Conflicts {
		if c == msg {
			return
		}
	}
	s.state.Conflicts = append(s.state.Conflicts, msg)
	slog.Warn("Memory sync conflict", "message", msg)
}

func (s *Syncer) clearConflictsLocked(prefix string) {
	kept := s.state.Conflicts[:0]
	for _, c := range s.state.Conflicts {
		if !strings.HasPrefix(c, prefix) {
			kept = append(kept, c)
		}
	}
	s.state.Conflicts = kept
}

func (s *Syncer) queueLocked(op pendingOp) {
	key := noteKey(op.Scope, op.Name)
	for i := range s.state.Pending {
		if noteKey(s.state.Pending[i].Scope, s.state.Pending[i].Name) == key {
			// Keep the latest write for this note.
			if s.state.Pending[i].Kind == "create" && op.Kind == "replace" {
				op.Mode = "create"
			}
			s.state.Pending[i] = op
			return
		}
	}
	s.state.Pending = append(s.state.Pending, op)
}

func (s *Syncer) isPendingLocked(scope Scope, name string) bool {
	key := noteKey(scope, name)
	for _, op := range s.state.Pending {
		if noteKey(op.Scope, op.Name) == key {
			return true
		}
	}
	return false
}

// afterWrite pushes a note that was just written to disk. A network
// failure queues the push; a conflict is recorded, never silently
// overwritten.
func (s *Syncer) afterWrite(scope Scope, name, body string, replace bool) {
	if s == nil {
		return
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	key := noteKey(scope, name)
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()

	localAt := s.now().UTC()
	st, tracked := s.state.Notes[key]
	base := 0
	if tracked {
		base = st.Version
	}
	mode := "create"
	if replace {
		mode = "replace"
	}
	err := s.pushWriteLocked(ctx, scope, name, body, mode, base)
	if err != nil {
		var conflict *ConflictError
		if errors.As(err, &conflict) {
			s.resolveWriteConflictLocked(ctx, scope, name, body, localAt, conflict)
			return
		}
		s.queueLocked(pendingOp{Kind: mode, Scope: scope, Name: name, Body: body, Mode: mode, BaseVersion: base, WrittenAt: localAt})
		s.state.Status = fmt.Sprintf("Saved locally; sync with %s is queued.", s.identity.ProjectKey)
		s.saveLocked()
		slog.Info("Memory write queued for sync", "scope", scope, "name", name, "error", err)
		return
	}
}

// resolveWriteConflictLocked applies the one conflict rule to a write the
// account refused: the newer note wins and the older copy is kept marked
// superseded. A conflict whose times cannot be read is queued, never
// decided blindly.
func (s *Syncer) resolveWriteConflictLocked(ctx context.Context, scope Scope, name, body string, localAt time.Time, conflict *ConflictError) {
	if conflict.Current == nil {
		s.addConflictLocked(fmt.Sprintf("%s note %q: %s; the local note was kept", scope, name, conflict.Reason))
		s.saveLocked()
		return
	}
	key := noteKey(scope, name)
	local := Revision{Body: body, UpdatedAt: localAt}
	account := Revision{Body: conflict.Current.Body}
	note, found, err := s.remote.NoteAt(ctx, s.identity.ProjectKey, scope, name)
	if err != nil {
		s.queueLocked(pendingOp{Kind: "replace", Scope: scope, Name: name, Body: body, Mode: "replace", BaseVersion: conflict.Current.Version, WrittenAt: localAt})
		s.state.Status = fmt.Sprintf("Saved locally; sync with %s is queued.", s.identity.ProjectKey)
		s.saveLocked()
		return
	}
	if found {
		account.UpdatedAt = note.UpdatedAt
		if note.Version > conflict.Current.Version {
			conflict.Current.Version = note.Version
		}
	}
	res := ResolveConflict(local, account)
	if res.WinnerSide == "local" {
		wres, werr := s.remote.Put(ctx, name, scope, s.projectKeyFor(scope), body, "replace", conflict.Current.Version)
		if werr != nil {
			s.queueLocked(pendingOp{Kind: "replace", Scope: scope, Name: name, Body: body, Mode: "replace", BaseVersion: conflict.Current.Version, WrittenAt: localAt})
			s.state.Status = fmt.Sprintf("Saved locally; sync with %s is queued.", s.identity.ProjectKey)
			s.saveLocked()
		} else {
			s.recordWriteLocked(key, wres, body)
		}
		s.keepLoserLocked(ctx, scope, name, res)
		return
	}
	store, serr := s.stores.store(scope)
	if serr != nil {
		s.addConflictLocked(fmt.Sprintf("%s note %q: %s; the local note was kept", scope, name, conflict.Reason))
		s.saveLocked()
		return
	}
	if _, aerr := store.Add(name, account.Body); aerr != nil {
		s.addConflictLocked(fmt.Sprintf("%s note %q: %s; the local note was kept", scope, name, conflict.Reason))
		s.saveLocked()
		return
	}
	s.keepLoserLocked(ctx, scope, name, res)
	s.state.Notes[key] = noteState{Version: conflict.Current.Version, BodyHash: hashBody(account.Body), UpdatedAt: account.UpdatedAt}
	s.clearConflictsLocked(fmt.Sprintf("%s note %q", scope, name))
	s.state.Status = fmt.Sprintf("Kept the newer %s note %q from your account; the older copy is kept as superseded.", scope, name)
	s.saveLocked()
}

// keepLoserLocked stores the losing version marked superseded, locally
// and on the account. A loser that says the same thing as the winner is
// not kept twice.
func (s *Syncer) keepLoserLocked(ctx context.Context, scope Scope, name string, res Resolution) {
	if strings.TrimSpace(res.Loser.Body) == "" || strings.TrimRight(res.Loser.Body, "\n") == strings.TrimRight(res.Winner.Body, "\n") {
		return
	}
	winnerAt := res.Winner.UpdatedAt
	loserAt := res.Loser.UpdatedAt
	if winnerAt.IsZero() {
		winnerAt = s.now().UTC()
	}
	if loserAt.IsZero() {
		loserAt = winnerAt
	}
	supName, marked, err := s.stores.storedSuperseded(scope, name, winnerAt, loserAt, res.Loser.Body)
	if err != nil {
		return
	}
	s.pushSupersededLocked(ctx, scope, supName, marked)
}

// pushSuperseded creates the marked copy on the account. An account that
// already has that superseded name already keeps the old version.
func (s *Syncer) pushSupersededLocked(ctx context.Context, scope Scope, name, body string) {
	key := noteKey(scope, name)
	res, err := s.remote.Put(ctx, name, scope, s.projectKeyFor(scope), body, "create", 0)
	if err != nil {
		var conflict *ConflictError
		if errors.As(err, &conflict) {
			if conflict.Reason == "exists" {
				if conflict.Current != nil {
					s.state.Notes[key] = noteState{Version: conflict.Current.Version, BodyHash: hashBody(conflict.Current.Body), UpdatedAt: s.now().UTC()}
					s.saveLocked()
				}
				return
			}
		}
		s.queueLocked(pendingOp{Kind: "create", Scope: scope, Name: name, Body: body, Mode: "create", WrittenAt: s.now().UTC()})
		s.saveLocked()
		return
	}
	s.state.Notes[key] = noteState{Version: res.Version, BodyHash: hashBody(body), UpdatedAt: res.UpdatedAt}
	s.saveLocked()
}

func (s *Syncer) pushSuperseded(scope Scope, name, body string) {
	if s == nil {
		return
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	s.pushSupersededLocked(ctx, scope, name, body)
}

func (s *Syncer) pushWriteLocked(ctx context.Context, scope Scope, name, body, mode string, base int) error {
	key := noteKey(scope, name)
	if mode == "replace" {
		if base <= 0 {
			// Not tracked yet: create first. An "exists" conflict goes
			// back to the caller, which decides it by time.
			res, err := s.remote.Put(ctx, name, scope, s.projectKeyFor(scope), body, "create", 0)
			if err != nil {
				return err
			}
			s.recordWriteLocked(key, res, body)
			return nil
		}
		res, err := s.remote.Put(ctx, name, scope, s.projectKeyFor(scope), body, "replace", base)
		if err != nil {
			return err
		}
		s.recordWriteLocked(key, res, body)
		return nil
	}
	res, err := s.remote.Put(ctx, name, scope, s.projectKeyFor(scope), body, "create", 0)
	if err != nil {
		return err
	}
	s.recordWriteLocked(key, res, body)
	return nil
}

func (s *Syncer) projectKeyFor(scope Scope) string {
	if scope == ScopeGlobal {
		return ""
	}
	return s.identity.ProjectKey
}

func (s *Syncer) recordWriteLocked(key string, res PutResult, body string) {
	s.state.Notes[key] = noteState{
		Version:   res.Version,
		BodyHash:  hashBody(body),
		UpdatedAt: res.UpdatedAt,
	}
	s.clearConflictsLocked(fmt.Sprintf("%s note %q", scopeOfKey(key), nameOfKey(key)))
	// A successful write supersedes any queued write for the same note.
	kept := s.state.Pending[:0]
	name := key[strings.Index(key, "/")+1:]
	for _, op := range s.state.Pending {
		if noteKey(op.Scope, op.Name) == key {
			continue
		}
		kept = append(kept, op)
	}
	s.state.Pending = kept
	s.state.Status = fmt.Sprintf("Synced %q with %s.", name, s.identity.ProjectKey)
	s.saveLocked()
}

// afterForget deletes the note from the account after a local forget.
func (s *Syncer) afterForget(scope Scope, name string) {
	if s == nil {
		return
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	key := noteKey(scope, name)
	st, tracked := s.state.Notes[key]
	if !tracked || st.Version <= 0 {
		delete(s.state.Notes, key)
		s.saveLocked()
		return
	}
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	err := s.remote.Delete(ctx, name, scope, s.projectKeyFor(scope), st.Version)
	if err == nil || errors.Is(err, ErrRemoteNotFound) {
		delete(s.state.Notes, key)
		kept := s.state.Pending[:0]
		for _, op := range s.state.Pending {
			if noteKey(op.Scope, op.Name) == key {
				continue
			}
			kept = append(kept, op)
		}
		s.state.Pending = kept
		s.saveLocked()
		return
	}
	var conflict *ConflictError
	if errors.As(err, &conflict) {
		s.addConflictLocked(fmt.Sprintf("%s note %q was forgotten locally but the account has a newer copy", scope, name))
		s.saveLocked()
		return
	}
	s.queueLocked(pendingOp{Kind: "forget", Scope: scope, Name: name, BaseVersion: st.Version})
	s.state.Status = fmt.Sprintf("Forgot locally; account delete for %s is queued.", s.identity.ProjectKey)
	s.saveLocked()
}

// Sync runs a full startup pass: first-sign-in upload, then refresh from
// the account, then drain queued writes.
func (s *Syncer) Sync(ctx context.Context) SyncResult {
	if s == nil {
		return SyncResult{}
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	result := SyncResult{}
	if !s.state.Uploaded {
		uploaded, already := s.uploadLocalLocked(ctx)
		result.Uploaded = uploaded
		result.Already = already
		s.state.Uploaded = true
		if uploaded > 0 || already > 0 {
			s.state.Status = fmt.Sprintf("Uploaded %d notes for %s; %d already on your account.", uploaded, s.identity.ProjectKey, already)
			slog.Info("Memory uploaded to account", "project", s.identity.ProjectKey, "uploaded", uploaded, "already", already)
			result.Status = s.state.Status
		} else {
			s.state.Status = fmt.Sprintf("Synced with %s.", s.identity.ProjectKey)
		}
		s.saveLocked()
	}
	if refreshed, err := s.refreshLocked(ctx); err == nil {
		result.Refreshed = refreshed
	} else {
		slog.Debug("Memory refresh failed", "error", err)
		if result.Status == "" {
			s.state.Status = fmt.Sprintf("Could not refresh memory from your account: %v", err)
		}
	}
	s.drainPendingLocked(ctx)
	result.Pending = len(s.state.Pending)
	result.Conflicts = len(s.state.Conflicts)
	if result.Status == "" && result.Pending == 0 && result.Conflicts == 0 && s.state.Status == "" {
		s.state.Status = fmt.Sprintf("Synced with %s.", s.identity.ProjectKey)
	}
	if result.Status == "" {
		result.Status = s.state.Status
	}
	s.saveLocked()
	return result
}

// uploadLocalLocked uploads notes that are only on disk with mode create.
// It never replaces an account note and never deletes local files.
func (s *Syncer) uploadLocalLocked(ctx context.Context) (uploaded, already int) {
	for _, scope := range []Scope{ScopeRepo, ScopeGlobal} {
		docs, err := s.stores.Documents(scope)
		if err != nil {
			continue
		}
		sort.Slice(docs, func(i, j int) bool { return docs[i].Name < docs[j].Name })
		for _, doc := range docs {
			key := noteKey(scope, doc.Name)
			if _, tracked := s.state.Notes[key]; tracked {
				continue
			}
			if s.isPendingLocked(scope, doc.Name) {
				continue
			}
			res, err := s.remote.Put(ctx, doc.Name, scope, s.projectKeyFor(scope), doc.Body, "create", 0)
			if err != nil {
				var conflict *ConflictError
				if errors.As(err, &conflict) && conflict.Reason == "exists" && conflict.Current != nil {
					local := Revision{Body: doc.Body, UpdatedAt: doc.Updated}
					account := Revision{Body: conflict.Current.Body}
					if note, found, lerr := s.remote.NoteAt(ctx, s.identity.ProjectKey, scope, doc.Name); lerr == nil && found {
						account.UpdatedAt = note.UpdatedAt
						if note.Version > conflict.Current.Version {
							conflict.Current.Version = note.Version
						}
					}
					decision := ResolveConflict(local, account)
					if decision.WinnerSide == "local" {
						if wres, werr := s.remote.Put(ctx, doc.Name, scope, s.projectKeyFor(scope), doc.Body, "replace", conflict.Current.Version); werr == nil {
							uploaded++
							s.state.Notes[key] = noteState{Version: wres.Version, BodyHash: hashBody(doc.Body), UpdatedAt: wres.UpdatedAt}
							s.keepLoserLocked(ctx, scope, doc.Name, decision)
							continue
						}
					}
					already++
					s.state.Notes[key] = noteState{
						Version:   conflict.Current.Version,
						BodyHash:  hashBody(account.Body),
						UpdatedAt: account.UpdatedAt,
					}
					if decision.WinnerSide == "account" {
						s.keepLoserLocked(ctx, scope, doc.Name, decision)
					}
					continue
				}
				if errors.As(err, &conflict) && conflict.Reason == "exists" {
					already++
					continue
				}
				s.queueLocked(pendingOp{Kind: "create", Scope: scope, Name: doc.Name, Body: doc.Body, Mode: "create", WrittenAt: doc.Updated})
				return uploaded, already
			}
			uploaded++
			s.state.Notes[key] = noteState{
				Version:   res.Version,
				BodyHash:  hashBody(doc.Body),
				UpdatedAt: res.UpdatedAt,
			}
		}
	}
	return uploaded, already
}

// refreshLocked pulls the account export into the local disk cache.
func (s *Syncer) refreshLocked(ctx context.Context) (int, error) {
	notes, err := s.remote.Export(ctx, s.identity.ProjectKey, true)
	if err != nil {
		return 0, err
	}
	remote := make(map[string]RemoteNote, len(notes))
	for _, note := range notes {
		if note.Scope != ScopeRepo && note.Scope != ScopeGlobal {
			continue
		}
		if err := validateAndSizeRemote(note); err != nil {
			continue
		}
		remote[noteKey(note.Scope, note.Name)] = note
	}
	refreshed := 0
	for key, note := range remote {
		store, err := s.stores.store(note.Scope)
		if err != nil {
			continue
		}
		entry, _, getErr := store.Get(note.Name)
		_ = entry
		if getErr != nil {
			if _, err := store.Add(note.Name, note.Body); err == nil {
				refreshed++
			}
		} else {
			_, localBody, _ := store.Get(note.Name)
			if strings.TrimRight(localBody, "\n") != strings.TrimRight(note.Body, "\n") {
				decision := ResolveConflict(
					Revision{Body: localBody, UpdatedAt: entry.Updated},
					Revision{Body: note.Body, UpdatedAt: note.UpdatedAt},
				)
				if decision.WinnerSide == "account" {
					if _, err := store.Add(note.Name, note.Body); err == nil {
						refreshed++
					}
					s.keepLoserLocked(ctx, note.Scope, note.Name, decision)
				} else {
					// The local copy is newer: keep it and push it over the
					// account's older text, which stays as superseded.
					if wres, werr := s.remote.Put(ctx, note.Name, note.Scope, s.projectKeyFor(note.Scope), localBody, "replace", note.Version); werr == nil {
						note.Version, note.UpdatedAt = wres.Version, wres.UpdatedAt
						refreshed++
					} else {
						s.queueLocked(pendingOp{Kind: "replace", Scope: note.Scope, Name: note.Name, Body: localBody, Mode: "replace", BaseVersion: note.Version, WrittenAt: entry.Updated})
					}
					s.keepLoserLocked(ctx, note.Scope, note.Name, decision)
				}
			}
		}
		s.state.Notes[key] = noteState{
			Version:   note.Version,
			BodyHash:  hashBody(note.Body),
			UpdatedAt: note.UpdatedAt,
		}
	}
	// A note the account no longer has, and that the local cache has not
	// changed, was forgotten on another machine: remove the disk copy.
	for key, st := range s.state.Notes {
		if _, exists := remote[key]; exists {
			continue
		}
		if s.isPendingLocked(scopeOfKey(key), nameOfKey(key)) {
			continue
		}
		scope := scopeOfKey(key)
		name := nameOfKey(key)
		store, err := s.stores.store(scope)
		if err != nil {
			continue
		}
		_, body, getErr := store.Get(name)
		if getErr == nil {
			if hashBody(body) != st.BodyHash {
				// Local edits that never reached the account stay local.
				continue
			}
			_ = store.Remove(name)
			refreshed++
		}
		delete(s.state.Notes, key)
	}
	s.saveLocked()
	return refreshed, nil
}

func validateAndSizeRemote(note RemoteNote) error {
	if err := knowledge.ValidateName(note.Name); err != nil {
		return err
	}
	if strings.TrimSpace(note.Body) == "" {
		return errors.New("empty body")
	}
	if len(note.Body) > MaxRemoteBody+1 {
		return errors.New("body too large")
	}
	return nil
}

func scopeOfKey(key string) Scope {
	if strings.HasPrefix(key, string(ScopeGlobal)+"/") {
		return ScopeGlobal
	}
	return ScopeRepo
}

func nameOfKey(key string) string {
	if i := strings.Index(key, "/"); i >= 0 {
		return key[i+1:]
	}
	return key
}

// drainPendingLocked retries queued writes in order, stopping at the first
// transport failure so the queue survives offline periods.
func (s *Syncer) drainPendingLocked(ctx context.Context) {
	if len(s.state.Pending) == 0 {
		return
	}
	pending := append([]pendingOp(nil), s.state.Pending...)
	s.state.Pending = nil
	for i, op := range pending {
		err := s.drainOneLocked(ctx, op)
		if err == nil {
			continue
		}
		var conflict *ConflictError
		if errors.As(err, &conflict) {
			s.addConflictLocked(fmt.Sprintf("%s note %q: queued write conflicted (%s)", op.Scope, op.Name, conflict.Reason))
			continue
		}
		// Still offline: keep this and all remaining ops queued.
		s.state.Pending = append([]pendingOp{op}, pending[i+1:]...)
		return
	}
}

func (s *Syncer) drainOneLocked(ctx context.Context, op pendingOp) error {
	key := noteKey(op.Scope, op.Name)
	switch op.Kind {
	case "forget":
		err := s.remote.Delete(ctx, op.Name, op.Scope, s.projectKeyFor(op.Scope), op.BaseVersion)
		if err != nil && !errors.Is(err, ErrRemoteNotFound) {
			var conflict *ConflictError
			if errors.As(err, &conflict) {
				return err
			}
			return err
		}
		delete(s.state.Notes, key)
		return nil
	case "replace":
		res, err := s.remote.Put(ctx, op.Name, op.Scope, s.projectKeyFor(op.Scope), op.Body, "replace", op.BaseVersion)
		if err != nil {
			var conflict *ConflictError
			if errors.As(err, &conflict) {
				if conflict.Reason == "not found" || (conflict.Current == nil && conflict.Reason == "conflict") {
					res, err = s.remote.Put(ctx, op.Name, op.Scope, s.projectKeyFor(op.Scope), op.Body, "create", 0)
					if err != nil {
						return err
					}
					s.recordWriteLocked(key, res, op.Body)
					return nil
				}
				if conflict.Current == nil {
					return err
				}
				localAt := op.WrittenAt
				if localAt.IsZero() {
					localAt = s.now().UTC()
				}
				local := Revision{Body: op.Body, UpdatedAt: localAt}
				account := Revision{Body: conflict.Current.Body}
				if note, found, lerr := s.remote.NoteAt(ctx, s.identity.ProjectKey, op.Scope, op.Name); lerr == nil && found {
					account.UpdatedAt = note.UpdatedAt
					if note.Version > conflict.Current.Version {
						conflict.Current.Version = note.Version
					}
				}
				decision := ResolveConflict(local, account)
				if decision.WinnerSide != "local" {
					store, serr := s.stores.store(op.Scope)
					if serr != nil {
						return err
					}
					_, _ = store.Add(op.Name, account.Body)
					s.keepLoserLocked(ctx, op.Scope, op.Name, decision)
					s.state.Notes[key] = noteState{Version: conflict.Current.Version, BodyHash: hashBody(account.Body), UpdatedAt: account.UpdatedAt}
					s.saveLocked()
					return nil
				}
				res, err = s.remote.Put(ctx, op.Name, op.Scope, s.projectKeyFor(op.Scope), op.Body, "replace", conflict.Current.Version)
				if err != nil {
					return err
				}
				s.recordWriteLocked(key, res, op.Body)
				s.keepLoserLocked(ctx, op.Scope, op.Name, decision)
				return nil
			}
			return err
		}
		s.recordWriteLocked(key, res, op.Body)
		return nil
	default:
		res, err := s.remote.Put(ctx, op.Name, op.Scope, s.projectKeyFor(op.Scope), op.Body, "create", 0)
		if err != nil {
			return err
		}
		s.recordWriteLocked(key, res, op.Body)
		return nil
	}
}

// Status returns a short line for /memory describing where notes live.
func (s *Syncer) Status() string {
	if s == nil {
		return ""
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	parts := []string{}
	if s.state.Status != "" {
		parts = append(parts, s.state.Status)
	} else {
		parts = append(parts, fmt.Sprintf("Synced with %s.", s.identity.ProjectKey))
	}
	if n := len(s.state.Pending); n > 0 {
		parts = append(parts, fmt.Sprintf("%d write(s) queued for retry.", n))
	}
	for _, c := range s.state.Conflicts {
		parts = append(parts, "Conflict: "+c)
	}
	return strings.Join(parts, " ")
}
