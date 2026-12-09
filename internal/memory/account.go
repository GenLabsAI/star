package memory

// Account memory (GenLabsAI/star#50): notes belong to the user and a
// project, not to one laptop.
//
// The local file stays the first write and the only store when signed
// out. When a GenLabs session is present, the same note is read from and
// written to the account at /deca/v1/memory, keyed by the git remote
// normalised to github.com/owner/name. The account never expires or ages a
// note: a note changes only when someone writes or forgets it.

import (
	"bytes"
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
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"github.com/charmbracelet/crush/internal/cloud"
	"github.com/charmbracelet/crush/internal/knowledge"
)

// ErrNoProjectKey is returned instead of a broken project key when a
// signed-in user works in a folder that has no git remote. Such a folder
// cannot be recognised from a cloud machine, so its notes stay local.
var ErrNoProjectKey = errors.New("this folder has no git remote, so Star cannot key its notes to a project; add one with `git remote add origin <url>` to save them to your account")

const (
	// accountStateFile records the account version of each cached note,
	// so a cloud edit is seen as newer rather than as a stale conflict.
	// It sits beside the notes and is ignored by the store, which only
	// reads .md files.
	accountStateFile = ".account-state.json"
	// accountWriteTimeout bounds the push after a local save, so a turn
	// never waits long on the network. A failed push stays local and is
	// retried by the next save or sync.
	accountWriteTimeout = 8 * time.Second
	// accountMaxAttempts bounds the 409 retry: the server names the
	// version that won, and the write is retried as a replace at it.
	accountMaxAttempts = 3
)

// account is the resolved identity for one workspace: the project key and
// the credential to use.
type account struct {
	projectKey string
	client     *accountClient
}

// accountNote is one note as the API carries it.
type accountNote struct {
	Name      string `json:"name"`
	Scope     string `json:"scope"`
	Body      string `json:"body"`
	Version   int    `json:"version"`
	UpdatedAt string `json:"updated_at"`
}

// accountConflict is the 409 body: why the write was refused, and the note
// that is there now.
type accountConflict struct {
	Reason  string       `json:"reason"`
	Current *accountNote `json:"current"`
}

// putRequest is exactly the PUT body the API accepts.
type putRequest struct {
	Scope       Scope  `json:"scope"`
	ProjectKey  string `json:"project_key"`
	Body        string `json:"body"`
	Mode        string `json:"mode"`
	BaseVersion int    `json:"base_version"`
}

// accountClient talks to the three memory routes. The user credential is
// the sessionid cookie saved by `star login`, a Bearer DECA key, or both.
// A memory token, when set, may reach those three routes and nothing else.
type accountClient struct {
	baseURL   string
	sessionID string
	apiKey    string
	token     string
	http      *http.Client
}

func newAccountClient(baseURL, sessionID, apiKey string) *accountClient {
	return &accountClient{
		baseURL:   strings.TrimRight(baseURL, "/"),
		sessionID: sessionID,
		apiKey:    apiKey,
		http:      &http.Client{Timeout: 30 * time.Second},
	}
}

// isMemoryRoute reports whether a method and path are one of the three
// memory routes. A memory token is refused anywhere else.
func isMemoryRoute(method, path string) bool {
	switch method {
	case http.MethodGet:
		return path == "/deca/v1/memory/export"
	case http.MethodPut, http.MethodDelete:
		name := strings.TrimPrefix(path, "/deca/v1/memory/")
		return name != path && name != "" && !strings.Contains(name, "/")
	}
	return false
}

// do sends one request and returns the body and status. A memory token is
// checked against the three routes before any request is built, so it
// cannot leak to another endpoint.
func (c *accountClient) do(ctx context.Context, method, path string, query url.Values, payload any) ([]byte, int, error) {
	if c.token != "" && !isMemoryRoute(method, path) {
		return nil, 0, fmt.Errorf("Memory token is only valid on the memory routes, not %s %s", method, path)
	}
	var encoded []byte
	if payload != nil {
		data, err := json.Marshal(payload)
		if err != nil {
			return nil, 0, fmt.Errorf("Failed to encode memory request: %w", err)
		}
		encoded = data
	}
	target := c.baseURL + path
	if len(query) > 0 {
		target += "?" + query.Encode()
	}
	var body io.Reader
	if encoded != nil {
		body = bytes.NewReader(encoded)
	}
	req, err := http.NewRequestWithContext(ctx, method, target, body)
	if err != nil {
		return nil, 0, fmt.Errorf("Failed to build memory request: %w", err)
	}
	if encoded != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	if c.sessionID != "" {
		req.AddCookie(&http.Cookie{Name: "sessionid", Value: c.sessionID})
	}
	switch {
	case c.token != "":
		req.Header.Set("Authorization", "Bearer "+c.token)
	case c.apiKey != "":
		req.Header.Set("Authorization", "Bearer "+c.apiKey)
	}
	req.Header.Set("User-Agent", "star-memory")

	resp, err := c.http.Do(req)
	if err != nil {
		return nil, 0, fmt.Errorf("Memory request failed: %w", err)
	}
	defer resp.Body.Close()
	data, readErr := io.ReadAll(io.LimitReader(resp.Body, 8<<20))
	if readErr != nil {
		return nil, resp.StatusCode, fmt.Errorf("Failed to read memory response: %w", readErr)
	}
	return data, resp.StatusCode, nil
}

func accountError(status int, body []byte) error {
	text := strings.TrimSpace(string(body))
	if len(text) > 300 {
		text = text[:300] + "..."
	}
	if text == "" {
		return fmt.Errorf("Memory request failed: HTTP %d", status)
	}
	return fmt.Errorf("Memory request failed: HTTP %d: %s", status, text)
}

// export reads every note for this user in one project, plus global notes.
func (c *accountClient) export(ctx context.Context, projectKey string, includeGlobal bool) ([]accountNote, error) {
	query := url.Values{}
	query.Set("project_key", projectKey)
	if includeGlobal {
		query.Set("include_global", "true")
	}
	body, status, err := c.do(ctx, http.MethodGet, "/deca/v1/memory/export", query, nil)
	if err != nil {
		return nil, err
	}
	if status != http.StatusOK {
		return nil, accountError(status, body)
	}
	var out struct {
		Notes []accountNote `json:"notes"`
	}
	if err := json.Unmarshal(body, &out); err != nil {
		return nil, fmt.Errorf("Failed to decode memory export: %w", err)
	}
	return out.Notes, nil
}

// put writes one note. A 409 is not an error: it names the note that is
// there now, and the caller retries as a replace at that version.
func (c *accountClient) put(ctx context.Context, projectKey string, scope Scope, name, body, mode string, baseVersion int) (accountNote, *accountConflict, error) {
	key := projectKey
	if scope == ScopeGlobal {
		// Global notes belong to the user and carry no project key.
		key = ""
	}
	payload := putRequest{
		Scope:       scope,
		ProjectKey:  key,
		Body:        body,
		Mode:        mode,
		BaseVersion: baseVersion,
	}
	data, status, err := c.do(ctx, http.MethodPut, "/deca/v1/memory/"+url.PathEscape(name), nil, payload)
	if err != nil {
		return accountNote{}, nil, err
	}
	switch status {
	case http.StatusOK:
		var note accountNote
		if err := json.Unmarshal(data, &note); err != nil {
			return accountNote{}, nil, fmt.Errorf("Failed to decode memory write: %w", err)
		}
		if note.Name == "" {
			note.Name = name
		}
		return note, nil, nil
	case http.StatusConflict:
		conflict, err := decodeConflict(data)
		if err != nil {
			return accountNote{}, nil, err
		}
		return accountNote{}, conflict, nil
	}
	return accountNote{}, nil, accountError(status, data)
}

// remove deletes one note at an expected version. A missing note is done;
// a stale version names the current one so the caller can retry.
func (c *accountClient) remove(ctx context.Context, projectKey string, scope Scope, name string, baseVersion int) (bool, *accountConflict, error) {
	key := projectKey
	if scope == ScopeGlobal {
		key = ""
	}
	query := url.Values{}
	query.Set("scope", string(scope))
	query.Set("project_key", key)
	query.Set("base_version", strconv.Itoa(baseVersion))
	data, status, err := c.do(ctx, http.MethodDelete, "/deca/v1/memory/"+url.PathEscape(name), query, nil)
	if err != nil {
		return false, nil, err
	}
	switch status {
	case http.StatusOK:
		return true, nil, nil
	case http.StatusNotFound:
		return false, nil, nil
	case http.StatusConflict:
		conflict, err := decodeConflict(data)
		if err != nil {
			return false, nil, err
		}
		return true, conflict, nil
	}
	return false, nil, accountError(status, data)
}

func decodeConflict(data []byte) (*accountConflict, error) {
	var conflict accountConflict
	if err := json.Unmarshal(data, &conflict); err != nil {
		return nil, fmt.Errorf("Failed to decode memory conflict: %w", err)
	}
	return &conflict, nil
}

// accountCredential reports the saved sign-in, if any. A Bearer DECA key
// is a credential too, so a headless machine can sync without a cookie.
func accountCredential() (sessionID, apiKey string, ok bool) {
	sessionID = cloud.SessionCredential()
	apiKey = strings.TrimSpace(os.Getenv("DECA_API_KEY"))
	return sessionID, apiKey, sessionID != "" || apiKey != ""
}

// AttachAccount resolves who the user is and which project this workspace
// is, once per store. Signed out is not an error: the stores stay local.
// Signed in without a git remote returns ErrNoProjectKey and leaves the
// stores local, because there is no honest key to send.
func (s *Stores) AttachAccount(ctx context.Context) error {
	s.accountMu.Lock()
	defer s.accountMu.Unlock()
	s.account = nil
	s.accountErr = nil

	sessionID, apiKey, ok := accountCredential()
	if !ok {
		return nil
	}
	if s.projectDir == "" {
		s.accountErr = ErrNoProjectKey
		return ErrNoProjectKey
	}
	repo, found := cloud.DetectRepo(ctx, s.projectDir)
	key := ""
	if found {
		key = repo.ProjectKey()
	}
	if key == "" {
		s.accountErr = ErrNoProjectKey
		return ErrNoProjectKey
	}
	s.account = &account{
		projectKey: key,
		client:     newAccountClient(cloud.APIBaseURL(), sessionID, apiKey),
	}
	return nil
}

// AccountSignedIn reports whether notes are read from and written to the
// account.
func (s *Stores) AccountSignedIn() bool {
	s.accountMu.Lock()
	defer s.accountMu.Unlock()
	return s.account != nil
}

// AccountSummary is one line for the tool reply and the /memory dialog: it
// says where a note went, or why it stayed on this machine.
func (s *Stores) AccountSummary() string {
	s.accountMu.Lock()
	defer s.accountMu.Unlock()
	switch {
	case s.account != nil && s.accountLastErr != nil:
		reason := s.accountLastErr.Error()
		if len(reason) > 120 {
			reason = reason[:120] + "..."
		}
		return "Kept on this machine: the account write failed (" + reason + ")."
	case s.account != nil:
		return "Account: " + s.account.projectKey + "."
	case errors.Is(s.accountErr, ErrNoProjectKey):
		return "Kept on this machine: this folder has no git remote, so it is not saved to your account."
	default:
		return ""
	}
}

// accountRecord is what the cache knows about one account note.
type accountRecord struct {
	Version   int    `json:"version"`
	UpdatedAt string `json:"updated_at,omitempty"`
	SHA256    string `json:"sha256"`
}

// accountState is the per-directory note index: name to account version.
type accountState struct {
	Notes map[string]accountRecord `json:"notes"`
}

func newAccountState() accountState {
	return accountState{Notes: map[string]accountRecord{}}
}

// SyncResult reports what one account sync did, for logs and tests.
type SyncResult struct {
	SignedOut bool
	// Uploaded counts local-only notes sent as creates.
	Uploaded int
	// Downloaded counts account notes written to the cache.
	Downloaded int
	// KeptLocal counts names the account already had. The local file is
	// kept untouched, so signing in never overwrites what the user wrote.
	KeptLocal int
	Removed   int
	Skipped   []string
	Pending   []string
}

// Sync reconciles the laptop cache with the account in both directions.
//
// A note with no account version is uploaded once, create-only: a second
// sync sees the recorded version and sends nothing. A note the account has
// a newer version of replaces the cache copy when the cache was unchanged;
// a local edit is kept so the next save resolves it with a replace. A name
// that exists on both sides keeps the local file, so signing in never
// overwrites what the user wrote. A note deleted on the account is removed
// from the cache, so a forget travels.
//
// Signed out, this does nothing and touches no network.
func (s *Stores) Sync(ctx context.Context) (SyncResult, error) {
	account, err := s.readAccount()
	if err != nil {
		return SyncResult{}, err
	}
	if account == nil {
		return SyncResult{SignedOut: true}, nil
	}

	notes, err := account.client.export(ctx, account.projectKey, true)
	if err != nil {
		return SyncResult{}, err
	}

	states := map[Scope]accountState{
		ScopeRepo:   s.readState(ScopeRepo),
		ScopeGlobal: s.readState(ScopeGlobal),
	}
	seen := map[Scope]map[string]bool{
		ScopeRepo:   {},
		ScopeGlobal: {},
	}
	var result SyncResult

	for _, note := range notes {
		scope, ok := parseScopeValue(note.Scope)
		if !ok || !accountNameOK(note.Name) {
			result.Skipped = append(result.Skipped, note.Name)
			continue
		}
		seen[scope][note.Name] = true
		st := states[scope]
		body := normalizeNoteBody(note.Body)
		remote := accountRecord{
			Version:   note.Version,
			UpdatedAt: note.UpdatedAt,
			SHA256:    noteSHA(body),
		}

		_, localBody, getErr := s.Get(scope, note.Name)
		if getErr != nil {
			// The cache has no copy: keep the account note on disk.
			if err := s.writeLocalNote(scope, note.Name, body, parseNoteTime(note.UpdatedAt)); err != nil {
				result.Pending = append(result.Pending, note.Name)
				continue
			}
			st.Notes[note.Name] = remote
			result.Downloaded++
			continue
		}

		recorded, known := st.Notes[note.Name]
		switch {
		case known && recorded.Version == note.Version:
			// Same version. A local edit stays until it is saved.
		case known && recorded.Version < note.Version:
			if noteSHA(normalizeNoteBody(localBody)) == recorded.SHA256 {
				// The cache was not changed here, so the newer account
				// copy is the answer.
				if err := s.writeLocalNote(scope, note.Name, body, parseNoteTime(note.UpdatedAt)); err != nil {
					result.Pending = append(result.Pending, note.Name)
					continue
				}
				result.Downloaded++
			}
			st.Notes[note.Name] = remote
		default:
			// No version is recorded for this name, so it exists on both
			// sides. Keep the local file exactly as it is: signing in must
			// not overwrite what the user wrote. The account version is
			// recorded, and an explicit save replaces the account note.
			if noteSHA(normalizeNoteBody(localBody)) != remote.SHA256 {
				result.KeptLocal++
			}
			st.Notes[note.Name] = remote
		}
	}

	// Local notes the export did not mention. A recorded version means the
	// note was deleted on the account; no version means it is only here.
	for _, scope := range []Scope{ScopeRepo, ScopeGlobal} {
		docs, err := s.Documents(scope)
		if err != nil {
			continue
		}
		st := states[scope]
		for _, doc := range docs {
			name := doc.Name
			if seen[scope][name] {
				continue
			}
			if !accountNameOK(name) {
				result.Skipped = append(result.Skipped, name)
				continue
			}
			recorded, known := st.Notes[name]
			if known && recorded.Version > 0 {
				// Deleted on the account: forget the cache copy too.
				if err := s.forgetLocal(scope, name); err != nil {
					result.Pending = append(result.Pending, name)
					continue
				}
				delete(st.Notes, name)
				result.Removed++
				continue
			}
			version, tookName, err := s.upload(ctx, account, scope, name, doc.Body)
			if err != nil {
				result.Pending = append(result.Pending, name)
				continue
			}
			st.Notes[name] = accountRecord{
				Version: version,
				SHA256:  noteSHA(normalizeNoteBody(doc.Body)),
			}
			if tookName {
				// The account already had this name. The local file is kept
				// exactly as it is, so nothing the user wrote is overwritten;
				// a later save replaces the account note on purpose.
				result.KeptLocal++
				continue
			}
			result.Uploaded++
		}
	}

	for scope, st := range states {
		if err := s.writeState(scope, st); err != nil {
			slog.Warn("Failed to record memory versions", "scope", scope, "error", err)
		}
	}
	if len(result.Skipped) > 0 {
		slog.Warn("Kept some notes local: the account does not accept their names", "notes", strings.Join(result.Skipped, ", "))
	}
	return result, nil
}

// upload sends one local-only note as a create. A taken name is not an
// error and does not overwrite anything: the account keeps its note, the
// laptop keeps its file, and only the version is adopted so signing in is
// repeatable and never makes a duplicate.
func (s *Stores) upload(ctx context.Context, account *account, scope Scope, name, body string) (version int, tookName bool, err error) {
	note, conflict, err := account.client.put(ctx, account.projectKey, scope, name, normalizeNoteBody(body), "create", 0)
	if err != nil {
		return 0, false, err
	}
	if conflict == nil {
		return note.Version, false, nil
	}
	if conflict.Current == nil {
		return 0, false, errors.New("Account refused the upload without naming the current note")
	}
	return conflict.Current.Version, true, nil
}

// pushNote writes one note to the account after the local file is safe.
// A 409 is retried as a replace at the version the server names, so a
// stale cache cannot silently drop a save.
func (s *Stores) pushNote(scope Scope, name, body string) error {
	account, err := s.readAccount()
	if err != nil || account == nil {
		// Signed out, or signed in with no project key: the file is the
		// whole answer and AccountSummary tells the user why.
		return nil
	}
	ctx, cancel := context.WithTimeout(context.Background(), accountWriteTimeout)
	defer cancel()
	pushErr := s.pushWithRetry(ctx, account, scope, name, body)
	s.setAccountError(pushErr)
	return pushErr
}

// pushWithRetry writes one note and retries a 409 as a replace at the
// version the server names, so a stale cache cannot drop a save.
func (s *Stores) pushWithRetry(ctx context.Context, account *account, scope Scope, name, body string) error {
	state := s.readState(scope)
	recorded := state.Notes[name]
	mode, base := "create", 0
	if recorded.Version > 0 {
		mode, base = "replace", recorded.Version
	}
	for attempt := 0; attempt < accountMaxAttempts; attempt++ {
		note, conflict, err := account.client.put(ctx, account.projectKey, scope, name, normalizeNoteBody(body), mode, base)
		if err != nil {
			return err
		}
		if conflict == nil {
			state.Notes[name] = accountRecord{
				Version:   note.Version,
				UpdatedAt: note.UpdatedAt,
				SHA256:    noteSHA(normalizeNoteBody(body)),
			}
			if err := s.writeState(scope, state); err != nil {
				return err
			}
			return nil
		}
		if conflict.Current == nil {
			return errors.New("Account refused the write without naming the current note")
		}
		// The server names the version that won. Retry as a replace at
		// it, so the note the user just wrote is not lost.
		mode, base = "replace", conflict.Current.Version
	}
	return errors.New("Account kept refusing the write; the note is still on this machine")
}

// deleteNote removes one note from the account after it is gone locally.
func (s *Stores) deleteNote(scope Scope, name string) error {
	account, err := s.readAccount()
	if err != nil || account == nil {
		return nil
	}
	ctx, cancel := context.WithTimeout(context.Background(), accountWriteTimeout)
	defer cancel()

	state := s.readState(scope)
	recorded := state.Notes[name]
	base := recorded.Version
	if base < 1 {
		base = 1
	}
	for attempt := 0; attempt < accountMaxAttempts; attempt++ {
		found, conflict, err := account.client.remove(ctx, account.projectKey, scope, name, base)
		if err != nil {
			return err
		}
		if !found || conflict == nil {
			delete(state.Notes, name)
			return s.writeState(scope, state)
		}
		if conflict.Current == nil {
			return errors.New("Account refused the delete without naming the current note")
		}
		base = conflict.Current.Version
	}
	return errors.New("Account kept refusing the delete; the note may still be there")
}

func (s *Stores) readAccount() (*account, error) {
	s.accountMu.Lock()
	defer s.accountMu.Unlock()
	return s.account, s.accountErr
}

func (s *Stores) setAccountError(err error) {
	s.accountMu.Lock()
	defer s.accountMu.Unlock()
	s.accountLastErr = err
}

func (s *Stores) statePath(scope Scope) (string, error) {
	store, err := s.store(scope)
	if err != nil {
		return "", err
	}
	return filepath.Join(store.Dir(), accountStateFile), nil
}

func (s *Stores) readState(scope Scope) accountState {
	state := newAccountState()
	path, err := s.statePath(scope)
	if err != nil {
		return state
	}
	data, err := os.ReadFile(path)
	if err != nil {
		return state
	}
	var stored accountState
	if err := json.Unmarshal(data, &stored); err != nil {
		return state
	}
	if stored.Notes != nil {
		state.Notes = stored.Notes
	}
	return state
}

func (s *Stores) writeState(scope Scope, state accountState) error {
	path, err := s.statePath(scope)
	if err != nil {
		return err
	}
	data, err := json.MarshalIndent(state, "", "  ")
	if err != nil {
		return fmt.Errorf("Failed to encode memory versions: %w", err)
	}
	data = append(data, '\n')
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return fmt.Errorf("Failed to create the memory directory: %w", err)
	}
	tmp := path + ".tmp"
	if err := os.WriteFile(tmp, data, 0o644); err != nil {
		return fmt.Errorf("Failed to write memory versions: %w", err)
	}
	if err := os.Rename(tmp, path); err != nil {
		_ = os.Remove(tmp)
		return fmt.Errorf("Failed to save memory versions: %w", err)
	}
	return nil
}

// writeLocalNote puts an account note in the cache, stamped with the
// server's updated_at so the listing order matches the account.
func (s *Stores) writeLocalNote(scope Scope, name, body string, updated time.Time) error {
	store, err := s.store(scope)
	if err != nil {
		return err
	}
	entry, err := store.Add(name, body)
	if err != nil {
		return err
	}
	if !updated.IsZero() {
		_ = os.Chtimes(entry.Path, updated, updated)
	}
	return nil
}

func (s *Stores) forgetLocal(scope Scope, name string) error {
	store, err := s.store(scope)
	if err != nil {
		return err
	}
	if err := store.Remove(name); err != nil && !strings.Contains(err.Error(), "No knowledge entry") {
		return err
	}
	return nil
}

func parseScopeValue(raw string) (Scope, bool) {
	switch Scope(strings.ToLower(strings.TrimSpace(raw))) {
	case ScopeRepo:
		return ScopeRepo, true
	case ScopeGlobal:
		return ScopeGlobal, true
	}
	return "", false
}

// normalizeNoteBody compares and sends the note without the trailing
// newline the file store adds.
func normalizeNoteBody(body string) string {
	return strings.TrimRight(body, "\n")
}

func noteSHA(body string) string {
	sum := sha256.Sum256([]byte(normalizeNoteBody(body)))
	return hex.EncodeToString(sum[:])
}

// parseNoteTime reads the server's ISO time. An unreadable time is not an
// error: the note still syncs, only its file timestamp is missing.
func parseNoteTime(raw string) time.Time {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return time.Time{}
	}
	for _, layout := range []string{time.RFC3339Nano, time.RFC3339, "2006-01-02T15:04:05"} {
		if parsed, err := time.Parse(layout, raw); err == nil {
			return parsed
		}
	}
	return time.Time{}
}

// accountNameOK reports whether a name is one the API accepts: a slug that
// starts and ends with a letter or digit, at most 64 characters.
func accountNameOK(name string) bool {
	if knowledge.ValidateName(name) != nil || name == "" || len(name) > 64 {
		return false
	}
	return isAlphaNumeric(name[0]) && isAlphaNumeric(name[len(name)-1])
}

func isAlphaNumeric(b byte) bool {
	return (b >= 'a' && b <= 'z') || (b >= '0' && b <= '9')
}
