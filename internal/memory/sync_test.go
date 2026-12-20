package memory

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/charmbracelet/crush/internal/knowledge"
	"github.com/stretchr/testify/require"
)

type fakeNote struct {
	Name       string
	Scope      string
	ProjectKey string
	Body       string
	Version    int
	UpdatedAt  time.Time
}

type fakeMemoryServer struct {
	t          *testing.T
	mu         sync.Mutex
	notes      map[string]*fakeNote // key: scope/project/name
	token      string
	failWrites bool
	failAll    bool
	requests   int
	server     *httptest.Server
}

func newFakeMemoryServer(t *testing.T, token string) *fakeMemoryServer {
	t.Helper()
	f := &fakeMemoryServer{t: t, notes: map[string]*fakeNote{}, token: token}
	f.server = httptest.NewServer(http.HandlerFunc(f.handle))
	t.Cleanup(f.server.Close)
	return f
}

func (f *fakeMemoryServer) key(scope, project, name string) string {
	return scope + "/" + project + "/" + name
}

func (f *fakeMemoryServer) seed(scope, project, name, body string, version int) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.notes[f.key(scope, project, name)] = &fakeNote{
		Name: name, Scope: scope, ProjectKey: project, Body: body, Version: version, UpdatedAt: time.Now().UTC(),
	}
}

func (f *fakeMemoryServer) get(scope, project, name string) *fakeNote {
	f.mu.Lock()
	defer f.mu.Unlock()
	if n := f.notes[f.key(scope, project, name)]; n != nil {
		copy := *n
		return &copy
	}
	return nil
}

func (f *fakeMemoryServer) writeJSON(w http.ResponseWriter, status int, v any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(v)
}

func (f *fakeMemoryServer) handle(w http.ResponseWriter, r *http.Request) {
	f.mu.Lock()
	f.requests++
	failAll := f.failAll
	failWrites := f.failWrites
	f.mu.Unlock()
	if r.Header.Get("Authorization") != "Bearer "+f.token {
		f.writeJSON(w, http.StatusUnauthorized, map[string]any{"error": "Unauthorized"})
		return
	}
	if failAll {
		f.writeJSON(w, http.StatusServiceUnavailable, map[string]any{"error": "offline"})
		return
	}
	if !strings.HasPrefix(r.URL.Path, "/deca/v1/memory/") {
		http.NotFound(w, r)
		return
	}
	rest := strings.TrimPrefix(r.URL.Path, "/deca/v1/memory/")
	if rest == "export" && r.Method == http.MethodGet {
		project := r.URL.Query().Get("project_key")
		includeGlobal := strings.EqualFold(r.URL.Query().Get("include_global"), "true")
		f.mu.Lock()
		notes := []map[string]any{}
		for _, n := range f.notes {
			if n.Scope == "global" && !includeGlobal {
				continue
			}
			if n.Scope == "repo" && n.ProjectKey != project {
				continue
			}
			notes = append(notes, map[string]any{
				"name":       n.Name,
				"scope":      n.Scope,
				"body":       n.Body,
				"version":    n.Version,
				"updated_at": n.UpdatedAt.Format(time.RFC3339Nano),
			})
		}
		f.mu.Unlock()
		f.writeJSON(w, http.StatusOK, map[string]any{"notes": notes})
		return
	}
	name := rest
	switch r.Method {
	case http.MethodPut:
		if failWrites {
			f.writeJSON(w, http.StatusServiceUnavailable, map[string]any{"error": "offline"})
			return
		}
		var payload struct {
			Scope       string `json:"scope"`
			ProjectKey  string `json:"project_key"`
			Body        string `json:"body"`
			Mode        string `json:"mode"`
			BaseVersion *int   `json:"base_version"`
		}
		require.NoError(f.t, json.NewDecoder(r.Body).Decode(&payload))
		if payload.Scope == "global" {
			payload.ProjectKey = ""
		}
		key := f.key(payload.Scope, payload.ProjectKey, name)
		f.mu.Lock()
		defer f.mu.Unlock()
		existing := f.notes[key]
		if payload.Mode == "create" {
			if existing != nil {
				f.writeJSON(w, http.StatusConflict, map[string]any{
					"reason":  "exists",
					"current": map[string]any{"body": existing.Body, "version": existing.Version},
				})
				return
			}
			n := &fakeNote{Name: name, Scope: payload.Scope, ProjectKey: payload.ProjectKey, Body: payload.Body, Version: 1, UpdatedAt: time.Now().UTC()}
			f.notes[key] = n
			f.writeJSON(w, http.StatusOK, map[string]any{"name": name, "version": n.Version, "updated_at": n.UpdatedAt.Format(time.RFC3339Nano)})
			return
		}
		if existing == nil {
			f.writeJSON(w, http.StatusNotFound, map[string]any{"error": "not found"})
			return
		}
		if payload.BaseVersion == nil || existing.Version != *payload.BaseVersion {
			f.writeJSON(w, http.StatusConflict, map[string]any{
				"reason":  "stale",
				"current": map[string]any{"body": existing.Body, "version": existing.Version},
			})
			return
		}
		existing.Body = payload.Body
		existing.Version++
		existing.UpdatedAt = time.Now().UTC()
		f.writeJSON(w, http.StatusOK, map[string]any{"name": name, "version": existing.Version, "updated_at": existing.UpdatedAt.Format(time.RFC3339Nano)})
	case http.MethodDelete:
		if failWrites {
			f.writeJSON(w, http.StatusServiceUnavailable, map[string]any{"error": "offline"})
			return
		}
		scope := r.URL.Query().Get("scope")
		project := r.URL.Query().Get("project_key")
		if scope == "global" {
			project = ""
		}
		base, _ := strconv.Atoi(r.URL.Query().Get("base_version"))
		key := f.key(scope, project, name)
		f.mu.Lock()
		defer f.mu.Unlock()
		existing := f.notes[key]
		if existing == nil {
			f.writeJSON(w, http.StatusNotFound, map[string]any{"error": "not found"})
			return
		}
		if existing.Version != base {
			f.writeJSON(w, http.StatusConflict, map[string]any{
				"reason":  "stale",
				"current": map[string]any{"body": existing.Body, "version": existing.Version},
			})
			return
		}
		delete(f.notes, key)
		f.writeJSON(w, http.StatusOK, map[string]any{"name": name, "deleted": true})
	default:
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
	}
}

func newSyncedStores(t *testing.T, fake *fakeMemoryServer, projectKey string) *Stores {
	t.Helper()
	dir := t.TempDir()
	stores := &Stores{
		repo:   knowledge.NewStoreAt(filepath.Join(dir, "repo")),
		global: knowledge.NewStoreAt(filepath.Join(dir, "global")),
	}
	identity := Identity{ProjectKey: projectKey, SignedIn: true, Token: fake.token, APIBase: fake.server.URL}
	remote := NewRemoteClient(fake.server.URL, fake.token)
	remote.maxAttempts = 1
	stores.identity = identity
	stores.syncer = newSyncer(stores, identity, remote, filepath.Join(dir, "memory-sync.json"))
	return stores
}

func TestParseProjectKey(t *testing.T) {
	cases := map[string]string{
		"git@github.com:GenLabsAI/Star.git":        "github.com/genlabsai/star",
		"https://github.com/GenLabsAI/Star.git":    "github.com/genlabsai/star",
		"https://user:pass@github.com/Acme/Widget": "github.com/acme/widget",
		"ssh://git@github.com/GenLabsAI/star.git":  "github.com/genlabsai/star",
		"":             "",
		"not a remote": "",
	}
	for raw, want := range cases {
		require.Equal(t, want, ParseProjectKey(raw), raw)
	}
}

// isolateAccountEnv clears every account credential and points the
// config and data directories at a temp home, so a developer's real
// sign-in cannot decide what a test sees.
func isolateAccountEnv(t *testing.T) string {
	t.Helper()
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("XDG_CONFIG_HOME", filepath.Join(home, "config"))
	t.Setenv("XDG_DATA_HOME", filepath.Join(home, "data"))
	t.Setenv("CRUSH_GLOBAL_CONFIG", filepath.Join(home, "config", "crush"))
	t.Setenv("CRUSH_GLOBAL_DATA", filepath.Join(home, "data", "crush"))
	t.Setenv("DECA_SESSION_ID", "")
	t.Setenv("DECA_API_KEY", "")
	t.Setenv("DECA_AGENT_API_BASE_URL", "")
	t.Setenv("DECA_AGENT_WORKER_TOKEN", "")
	return home
}

func TestResolveIdentityLocalFallback(t *testing.T) {
	isolateAccountEnv(t)
	dir := t.TempDir()
	identity := ResolveIdentity(dir)
	require.True(t, strings.HasPrefix(identity.ProjectKey, "local:"))
	require.True(t, identity.MachineOnly)
	require.False(t, identity.SignedIn)
}

func TestSignedOutStaysLocal(t *testing.T) {
	home := isolateAccountEnv(t)
	project := filepath.Join(home, "project")
	require.NoError(t, os.MkdirAll(project, 0o755))
	runGit(t, project, "init")
	runGit(t, project, "remote", "add", "origin", "git@github.com:Acme/Widget.git")
	stores := NewStores(project, filepath.Join(home, "project-data"))
	require.Nil(t, stores.syncer)
	require.Equal(t, "github.com/acme/widget", stores.Identity().ProjectKey)
	_, err := stores.Save(ScopeRepo, "local-note", "Still works locally.")
	require.NoError(t, err)
	require.Contains(t, stores.AccountStatus(), "Signed out")
}

func runGit(t *testing.T, dir string, args ...string) {
	t.Helper()
	cmd := exec.Command("git", append([]string{"-C", dir}, args...)...)
	out, err := cmd.CombinedOutput()
	require.NoError(t, err, string(out))
}

func TestRemoteReadIndexMatchesDisk(t *testing.T) {
	fake := newFakeMemoryServer(t, "tok")
	project := "github.com/genlabsai/star"
	fake.seed("repo", project, "ci-quirk", "CI runs with -count=1.", 3)
	fake.seed("global", "", "style", "Prefers table tests.", 2)
	fake.seed("repo", "github.com/other/repo", "foreign", "Not ours.", 1)

	stores := newSyncedStores(t, fake, project)
	result := stores.Sync(context.Background())
	require.Zero(t, result.Uploaded)
	require.Equal(t, 2, result.Refreshed)

	disk := &Stores{
		repo:   stores.repo,
		global: stores.global,
	}
	require.Equal(t, disk.Index(16, 2500), stores.Index(16, 2500))
	require.Contains(t, stores.Index(16, 2500), "ci-quirk")
	require.Contains(t, stores.Index(16, 2500), "style")
	require.NotContains(t, stores.Index(16, 2500), "foreign")

	// A note forgotten on another machine disappears on the next refresh.
	fake.mu.Lock()
	delete(fake.notes, fake.key("repo", project, "ci-quirk"))
	fake.mu.Unlock()
	stores.Sync(context.Background())
	require.False(t, stores.Has(ScopeRepo, "ci-quirk"))
	require.True(t, stores.Has(ScopeGlobal, "style"))
}

func TestSaveWritesAndReplaceUsesVersion(t *testing.T) {
	fake := newFakeMemoryServer(t, "tok")
	project := "github.com/genlabsai/star"
	stores := newSyncedStores(t, fake, project)

	_, err := stores.Save(ScopeRepo, "db-port", "Postgres is on 5433.")
	require.NoError(t, err)
	note := fake.get("repo", project, "db-port")
	require.NotNil(t, note)
	require.Equal(t, 1, note.Version)

	_, err = stores.Replace(ScopeRepo, "db-port", "Postgres is on 5434.")
	require.NoError(t, err)
	note = fake.get("repo", project, "db-port")
	require.Equal(t, 2, note.Version)
	require.Contains(t, note.Body, "5434")

	// Another machine moves the version on. Replace retries with the
	// current version instead of overwriting blindly at a stale one.
	fake.mu.Lock()
	fake.notes[fake.key("repo", project, "db-port")].Version = 5
	fake.mu.Unlock()
	_, err = stores.Replace(ScopeRepo, "db-port", "Postgres is on 5435.")
	require.NoError(t, err)
	note = fake.get("repo", project, "db-port")
	require.Equal(t, 6, note.Version)
	require.Contains(t, note.Body, "5435")
}

// TestCreateConflictNewerLocalWinsAndOldCopyKept: a local save is the
// newer write, so it wins the account collision; the account's older
// body is kept marked superseded instead of vanishing.
func TestCreateConflictNewerLocalWinsAndOldCopyKept(t *testing.T) {
	fake := newFakeMemoryServer(t, "tok")
	project := "github.com/genlabsai/star"
	fake.seed("repo", project, "ci-quirk", "Account body wins.", 4)
	stores := newSyncedStores(t, fake, project)

	_, err := stores.Save(ScopeRepo, "ci-quirk", "Local body.")
	require.NoError(t, err, "the local save still lands on disk")
	note := fake.get("repo", project, "ci-quirk")
	require.Contains(t, note.Body, "Local body.")
	require.Equal(t, 5, note.Version, "the newer local write replaced the account copy")
	require.NotContains(t, stores.AccountStatus(), "exists", "the conflict was decided, not left open")

	_, body, err := stores.Get(ScopeRepo, "ci-quirk")
	require.NoError(t, err)
	require.Contains(t, body, "Local body.")

	items, err := stores.List()
	require.NoError(t, err)
	require.Len(t, items, 2)
	var supersededName string
	for _, item := range items {
		if item.Superseded {
			supersededName = item.Name
		}
	}
	require.NotEmpty(t, supersededName)
	_, oldBody, err := stores.Get(ScopeRepo, supersededName)
	require.NoError(t, err)
	require.Contains(t, oldBody, "Account body wins.")
	require.Contains(t, oldBody, "Superseded by `ci-quirk`")

	// The account keeps the old body too, as its own marked note.
	var accountOld string
	fake.mu.Lock()
	for _, n := range fake.notes {
		if n.Name != "ci-quirk" && strings.Contains(n.Body, "Account body wins.") {
			accountOld = n.Body
		}
	}
	fake.mu.Unlock()
	require.Contains(t, accountOld, "Account body wins.")
	require.Contains(t, accountOld, "Superseded by `ci-quirk`")
}

func TestOfflineSaveQueuesAndDrainsLater(t *testing.T) {
	fake := newFakeMemoryServer(t, "tok")
	project := "github.com/genlabsai/star"
	stores := newSyncedStores(t, fake, project)
	fake.mu.Lock()
	fake.failWrites = true
	fake.mu.Unlock()

	_, err := stores.Save(ScopeRepo, "queued", "Saved while offline.")
	require.NoError(t, err)
	require.Nil(t, fake.get("repo", project, "queued"))
	require.Contains(t, stores.AccountStatus(), "queued")

	fake.mu.Lock()
	fake.failWrites = false
	fake.mu.Unlock()
	result := stores.Sync(context.Background())
	require.Zero(t, result.Pending)
	note := fake.get("repo", project, "queued")
	require.NotNil(t, note)
	require.Contains(t, note.Body, "offline")

	// Replacing while offline queues a replace and drains with the version.
	fake.mu.Lock()
	fake.failWrites = true
	fake.mu.Unlock()
	_, err = stores.Replace(ScopeRepo, "queued", "Replaced while offline.")
	require.NoError(t, err)
	fake.mu.Lock()
	fake.failWrites = false
	fake.mu.Unlock()
	stores.Sync(context.Background())
	note = fake.get("repo", project, "queued")
	require.Equal(t, 2, note.Version)
	require.Contains(t, note.Body, "Replaced")
}

func TestForgetRemovesFromAccount(t *testing.T) {
	fake := newFakeMemoryServer(t, "tok")
	project := "github.com/genlabsai/star"
	stores := newSyncedStores(t, fake, project)
	_, err := stores.Save(ScopeRepo, "temp-note", "Delete me.")
	require.NoError(t, err)
	require.NotNil(t, fake.get("repo", project, "temp-note"))
	require.NoError(t, stores.Forget(ScopeRepo, "temp-note"))
	require.Nil(t, fake.get("repo", project, "temp-note"))
}

func TestFirstSignInUploadCreateOnlyRepeatable(t *testing.T) {
	fake := newFakeMemoryServer(t, "tok")
	project := "github.com/genlabsai/star"
	stores := newSyncedStores(t, fake, project)
	_, err := stores.Save(ScopeRepo, "repo-a", "Repo note A.")
	require.NoError(t, err)
	_, err = stores.Save(ScopeRepo, "repo-b", "Local version of B.")
	require.NoError(t, err)
	_, err = stores.Save(ScopeGlobal, "global-a", "Global note.")
	require.NoError(t, err)
	// Writes already pushed; reset the server so the upload path runs on
	// a fresh account that already holds one of these names.
	fake.mu.Lock()
	fake.notes = map[string]*fakeNote{}
	fake.mu.Unlock()
	fake.seed("repo", project, "repo-b", "Account version of B.", 7)
	stores.syncer.mu.Lock()
	stores.syncer.state = syncState{Notes: map[string]noteState{}}
	stores.syncer.mu.Unlock()

	result := stores.Sync(context.Background())
	require.Equal(t, 2, result.Uploaded)
	require.Equal(t, 1, result.Already)
	require.Contains(t, result.Status, "Uploaded 2 notes for "+project+"; 1 already on your account.")
	require.Equal(t, "Account version of B.", fake.get("repo", project, "repo-b").Body)
	require.Equal(t, 7, fake.get("repo", project, "repo-b").Version)
	require.NotNil(t, fake.get("repo", project, "repo-a"))
	require.NotNil(t, fake.get("global", "", "global-a"))

	// Running it again is safe: nothing is uploaded twice or replaced.
	requests := fake.requests
	second := stores.Sync(context.Background())
	require.Zero(t, second.Uploaded)
	require.Zero(t, second.Already)
	require.Equal(t, 1, fake.get("repo", project, "repo-a").Version)
	require.Equal(t, 7, fake.get("repo", project, "repo-b").Version)
	require.Greater(t, fake.requests, requests, "refresh still runs")
}
