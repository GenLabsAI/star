package memory

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strconv"
	"strings"
	"sync"
	"testing"

	"github.com/stretchr/testify/require"
)

// fakeAccount is the three memory routes in one handler, with the same
// conflict rules as the real API: create on a taken name is 409 exists,
// replace on a stale version is 409 stale, and delete needs the version.
type fakeAccount struct {
	mu          sync.Mutex
	notes       map[string]accountNote
	puts        []putRequest
	putNames    []string
	rawPuts     []map[string]any
	deletes     []url.Values
	authHeaders []string
	requests    int
}

const testProject = "github.com/genlabsai/star"

func newFakeAccount() *fakeAccount {
	return &fakeAccount{notes: map[string]accountNote{}}
}

func noteKey(scope Scope, name string) string { return string(scope) + "/" + name }

func (f *fakeAccount) set(note accountNote) {
	f.notes[noteKey(Scope(note.Scope), note.Name)] = note
}

func (f *fakeAccount) conflict(w http.ResponseWriter, reason string, current accountNote) {
	w.WriteHeader(http.StatusConflict)
	_ = json.NewEncoder(w).Encode(map[string]any{
		"reason": reason,
		"current": map[string]any{
			"body":    current.Body,
			"version": current.Version,
		},
	})
}

func (f *fakeAccount) handler() http.Handler {
	mux := http.NewServeMux()
	mux.HandleFunc("/deca/v1/memory/export", func(w http.ResponseWriter, r *http.Request) {
		f.mu.Lock()
		defer f.mu.Unlock()
		f.requests++
		f.authHeaders = append(f.authHeaders, r.Header.Get("Authorization"))
		if r.URL.Query().Get("project_key") != testProject {
			w.WriteHeader(http.StatusBadRequest)
			return
		}
		includeGlobal := r.URL.Query().Get("include_global") == "true"
		notes := []accountNote{}
		for _, note := range f.notes {
			if note.Scope == string(ScopeGlobal) && !includeGlobal {
				continue
			}
			notes = append(notes, note)
		}
		_ = json.NewEncoder(w).Encode(map[string]any{"notes": notes})
	})
	mux.HandleFunc("/deca/v1/memory/", func(w http.ResponseWriter, r *http.Request) {
		f.mu.Lock()
		defer f.mu.Unlock()
		f.requests++
		name := strings.TrimPrefix(r.URL.Path, "/deca/v1/memory/")
		f.authHeaders = append(f.authHeaders, r.Header.Get("Authorization"))

		switch r.Method {
		case http.MethodPut:
			var raw map[string]any
			_ = json.NewDecoder(r.Body).Decode(&raw)
			f.rawPuts = append(f.rawPuts, raw)
			data, _ := json.Marshal(raw)
			var body putRequest
			_ = json.Unmarshal(data, &body)
			f.puts = append(f.puts, body)
			f.putNames = append(f.putNames, name)

			key := noteKey(body.Scope, name)
			current, exists := f.notes[key]
			if body.Mode == "create" {
				if exists {
					f.conflict(w, "exists", current)
					return
				}
				note := accountNote{Name: name, Scope: string(body.Scope), Body: body.Body, Version: 1}
				f.notes[key] = note
				_ = json.NewEncoder(w).Encode(note)
				return
			}
			if !exists {
				w.WriteHeader(http.StatusNotFound)
				return
			}
			if current.Version != body.BaseVersion {
				f.conflict(w, "stale", current)
				return
			}
			current.Body = body.Body
			current.Version++
			f.notes[key] = current
			_ = json.NewEncoder(w).Encode(current)
		case http.MethodDelete:
			f.deletes = append(f.deletes, r.URL.Query())
			scope := Scope(r.URL.Query().Get("scope"))
			key := noteKey(scope, name)
			current, exists := f.notes[key]
			if !exists {
				w.WriteHeader(http.StatusNotFound)
				return
			}
			base := r.URL.Query().Get("base_version")
			if base != strconv.Itoa(current.Version) {
				f.conflict(w, "stale", current)
				return
			}
			delete(f.notes, key)
			_ = json.NewEncoder(w).Encode(map[string]any{"name": name, "deleted": true})
		default:
			w.WriteHeader(http.StatusMethodNotAllowed)
		}
	})
	return mux
}

// newAccountStores gives the local stores a fake account, as if the user
// had signed in and the workspace had a git remote.
func newAccountStores(t *testing.T, handler http.Handler) *Stores {
	t.Helper()
	server := httptest.NewServer(handler)
	t.Cleanup(server.Close)
	stores := newTestStores(t)
	stores.account = &account{
		projectKey: testProject,
		client:     newAccountClient(server.URL, "sid-test", ""),
	}
	return stores
}

// TestSignedOutPathIsLocalOnly keeps today's behaviour: no credential means
// no network call, and every file operation still works.
func TestSignedOutPathIsLocalOnly(t *testing.T) {
	t.Parallel()

	stores := newTestStores(t)
	_, err := stores.Save(ScopeRepo, "offline-note", "This note only ever lives on this machine.")
	require.NoError(t, err)

	result, err := stores.Sync(context.Background())
	require.NoError(t, err)
	require.True(t, result.SignedOut)
	require.Empty(t, stores.AccountSummary())

	_, body, err := stores.Get(ScopeRepo, "offline-note")
	require.NoError(t, err)
	require.Contains(t, body, "only ever lives")
	require.NoError(t, stores.Forget(ScopeRepo, "offline-note"))
	require.False(t, stores.Has(ScopeRepo, "offline-note"))
}

// TestSignInUploadsLocalNotesOnce covers the first signed-in sync: notes
// already on disk go up as creates, and a second sync sends nothing.
func TestSignInUploadsLocalNotesOnce(t *testing.T) {
	t.Parallel()

	fake := newFakeAccount()
	stores := newAccountStores(t, fake.handler())

	// A note that existed before the user signed in. It bypasses Save, as
	// the old on-disk note would.
	_, err := stores.repo.Add("ci-quirk", "CI needs -count=1 because results are cached.")
	require.NoError(t, err)

	first, err := stores.Sync(context.Background())
	require.NoError(t, err)
	require.Equal(t, 1, first.Uploaded)
	require.Empty(t, first.Pending)
	require.Len(t, fake.puts, 1)
	require.Equal(t, "create", fake.puts[0].Mode)
	require.Equal(t, testProject, fake.puts[0].ProjectKey)
	require.Len(t, fake.rawPuts[0], 5, "the PUT body is exactly scope, project_key, body, mode, base_version")
	for _, key := range []string{"scope", "project_key", "body", "mode", "base_version"} {
		require.Contains(t, fake.rawPuts[0], key)
	}

	second, err := stores.Sync(context.Background())
	require.NoError(t, err)
	require.Zero(t, second.Uploaded, "a second sync must not duplicate the note")
	require.Len(t, fake.puts, 1, "the note is uploaded exactly once")
}

// TestStaleVersionRetriesAsReplace is the conflict rule: a 409 names the
// current version, and the write is retried as a replace at it.
func TestStaleVersionRetriesAsReplace(t *testing.T) {
	t.Parallel()

	fake := newFakeAccount()
	fake.set(accountNote{Name: "deploy", Scope: "repo", Body: "cloud v3", Version: 3})
	stores := newAccountStores(t, fake.handler())

	_, err := stores.repo.Add("deploy", "a stale local copy")
	require.NoError(t, err)
	require.NoError(t, stores.writeState(ScopeRepo, accountState{Notes: map[string]accountRecord{
		"deploy": {Version: 1, SHA256: noteSHA("a stale local copy")},
	}}))

	_, err = stores.Replace(ScopeRepo, "deploy", "the note the user just wrote")
	require.NoError(t, err)

	require.Len(t, fake.puts, 2)
	require.Equal(t, "replace", fake.puts[0].Mode)
	require.Equal(t, 1, fake.puts[0].BaseVersion)
	require.Equal(t, "replace", fake.puts[1].Mode, "the retry replaces the note the server named")
	require.Equal(t, 3, fake.puts[1].BaseVersion)
	require.Equal(t, "the note the user just wrote", fake.notes[noteKey(ScopeRepo, "deploy")].Body)
	require.Equal(t, 4, fake.notes[noteKey(ScopeRepo, "deploy")].Version)

	stored := stores.readState(ScopeRepo)
	require.Equal(t, 4, stored.Notes["deploy"].Version, "the new version is cached for the next write")
}

// TestCreateOnExistingNameKeepsTheLocalFile covers a local note whose name
// the account already has: it is not uploaded twice, neither copy is
// overwritten, and the version is recorded for the next save.
func TestCreateOnExistingNameKeepsTheLocalFile(t *testing.T) {
	t.Parallel()

	fake := newFakeAccount()
	fake.set(accountNote{Name: "style", Scope: "global", Body: "the account copy", Version: 2})
	stores := newAccountStores(t, fake.handler())

	_, err := stores.global.Add("style", "a different local copy of unknown age")
	require.NoError(t, err)

	result, err := stores.Sync(context.Background())
	require.NoError(t, err)
	require.Zero(t, result.Uploaded)
	require.Equal(t, 1, result.KeptLocal)
	require.Equal(t, "the account copy", fake.notes[noteKey(ScopeGlobal, "style")].Body)
	_, body, err := stores.Get(ScopeGlobal, "style")
	require.NoError(t, err)
	require.Contains(t, body, "a different local copy", "signing in must not overwrite the local file")
	require.Equal(t, 2, stores.readState(ScopeGlobal).Notes["style"].Version)
}

// TestCloudEditAppearsOnTheLaptop refreshes a cached note when the account
// version moved and the laptop did not edit it.
func TestCloudEditAppearsOnTheLaptop(t *testing.T) {
	t.Parallel()

	fake := newFakeAccount()
	fake.set(accountNote{Name: "queue", Scope: "repo", Body: "edited in the cloud", Version: 2})
	stores := newAccountStores(t, fake.handler())

	_, err := stores.repo.Add("queue", "the old laptop copy")
	require.NoError(t, err)
	require.NoError(t, stores.writeState(ScopeRepo, accountState{Notes: map[string]accountRecord{
		"queue": {Version: 1, SHA256: noteSHA("the old laptop copy")},
	}}))

	result, err := stores.Sync(context.Background())
	require.NoError(t, err)
	require.Equal(t, 1, result.Downloaded)

	_, body, err := stores.Get(ScopeRepo, "queue")
	require.NoError(t, err)
	require.Contains(t, body, "edited in the cloud")
	require.Equal(t, 2, stores.readState(ScopeRepo).Notes["queue"].Version)
}

// TestMemoryTokenOnlyReachesTheThreeRoutes is the credential boundary: a
// memory token cannot be sent anywhere but the memory routes.
func TestMemoryTokenOnlyReachesTheThreeRoutes(t *testing.T) {
	t.Parallel()

	fake := newFakeAccount()
	server := httptest.NewServer(fake.handler())
	t.Cleanup(server.Close)

	client := newAccountClient(server.URL, "", "")
	client.token = "deca_mem_test-token"

	_, _, err := client.do(context.Background(), http.MethodGet, "/deca/v1/profile", nil, nil)
	require.Error(t, err)
	require.Contains(t, err.Error(), "memory routes")
	require.Zero(t, fake.requests, "the token must not reach a non-memory route")

	notes, err := client.export(context.Background(), testProject, true)
	require.NoError(t, err)
	require.Empty(t, notes)
	require.Equal(t, 1, fake.requests)
	require.Equal(t, "Bearer deca_mem_test-token", fake.authHeaders[0])

	// The cookie and a user API key are not restricted: only a memory token
	// is bound to the three routes.
	userClient := newAccountClient(server.URL, "sid-test", "user-key")
	_, _, err = userClient.do(context.Background(), http.MethodGet, "/deca/v1/profile", nil, nil)
	require.NoError(t, err)
}

// TestNoRemoteIsAClearRefusal checks the honest answer for a signed-in
// folder with no git remote: no broken key, and notes stay local.
func TestNoRemoteIsAClearRefusal(t *testing.T) {
	t.Setenv("DECA_SESSION_ID", "sid-test")
	t.Setenv("DECA_API_KEY", "")

	stores := NewStores(t.TempDir(), "")

	err := stores.AttachAccount(context.Background())
	require.ErrorIs(t, err, ErrNoProjectKey)
	require.Contains(t, err.Error(), "git remote")
	require.False(t, stores.AccountSignedIn())
	require.Contains(t, stores.AccountSummary(), "no git remote")

	_, err = stores.Sync(context.Background())
	require.ErrorIs(t, err, ErrNoProjectKey)

	// Local notes still work and are not pushed anywhere.
	_, err = stores.Save(ScopeRepo, "local-note", "Nothing is lost without a remote.")
	require.NoError(t, err)
	_, body, err := stores.Get(ScopeRepo, "local-note")
	require.NoError(t, err)
	require.Contains(t, body, "Nothing is lost")
}
