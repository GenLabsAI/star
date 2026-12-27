package search

import (
	"context"
	"database/sql"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/charmbracelet/crush/internal/db"
	"github.com/charmbracelet/crush/internal/message"
	"github.com/stretchr/testify/require"
)

// cloudServer stands in for the account API's cloud session search route.
func cloudServer(t *testing.T, hits []map[string]any) *httptest.Server {
	t.Helper()
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/deca/v1/cloud/sessions" {
			http.NotFound(w, r)
			return
		}
		_ = json.NewEncoder(w).Encode(map[string]any{
			"hits":        hits,
			"has_more":    false,
			"next_cursor": nil,
		})
	}))
	t.Cleanup(server.Close)
	return server
}

func cloudHit(threadID, excerpt string) map[string]any {
	return map[string]any{
		"thread_id":   threadID,
		"title":       "",
		"project_key": "github.com/genlabsai/star",
		"excerpt":     excerpt,
		"timestamp":   "2026-12-12T09:24:23.269488+00:00",
		"sequence":    1,
		"kind":        "message",
		"score":       95.0,
	}
}

func TestRunMergesLocalAndCloudHits(t *testing.T) {
	dir := t.TempDir()
	f := newFixtureWithDir(t, dir)
	now := time.Now()
	f.session(t, "local-1", "Deploy checklist", now)
	f.say(t, "local-1", "m1", message.User, now, text("Run the deploy checklist for staging."))

	server := cloudServer(t, []map[string]any{
		cloudHit("e211f693-16a8-406c-9d64-0e35911544c3", "… Step two: deploy to the cloud machine"),
	})
	t.Setenv("DECA_AGENT_API_BASE_URL", server.URL)
	t.Setenv("DECA_SESSION_ID", "test-session")
	t.Setenv("DECA_API_KEY", "")

	resp, err := Run(t.Context(), Request{
		Query:          "deploy",
		Opts:           SearchOpts{Limit: 20},
		CurrentDir:     dir,
		CurrentDataDir: dir,
		Now:            now,
	})
	require.NoError(t, err)
	require.Equal(t, CloudOK, resp.Cloud.Status)
	require.Len(t, resp.Results, 2, "the local hit and the cloud hit share one list")

	sources := []string{resp.Results[0].Source, resp.Results[1].Source}
	require.Contains(t, sources, SourceLocal)
	require.Contains(t, sources, SourceCloud)

	var cloudRow Result
	for _, r := range resp.Results {
		if r.Source == SourceCloud {
			cloudRow = r
		}
	}
	require.Equal(t, "e211f693-16a8-406c-9d64-0e35911544c3", cloudRow.SessionID)
	require.Equal(t, "star", cloudRow.Project)
	require.Equal(t, "cloud text", cloudRow.PartLabel)
	require.Contains(t, cloudRow.Snippet, "{{deploy}}", "the cloud line marks the matched words")
	require.Greater(t, cloudRow.Time, int64(0))
}

func TestRunDropsCloudCopyOfALocalSession(t *testing.T) {
	dir := t.TempDir()
	f := newFixtureWithDir(t, dir)
	now := time.Now()
	sessionID := "e211f693-16a8-406c-9d64-0e35911544c3"
	f.session(t, sessionID, "Cloud steps run from this laptop", now)
	f.say(t, sessionID, "m1", message.User, now, text("Run CLOUD-STEP-TWO and show the output."))

	server := cloudServer(t, []map[string]any{
		cloudHit(sessionID, "… Step two: CLOUD-STEP-TWO"),
	})
	t.Setenv("DECA_AGENT_API_BASE_URL", server.URL)
	t.Setenv("DECA_SESSION_ID", "test-session")
	t.Setenv("DECA_API_KEY", "")

	resp, err := Run(t.Context(), Request{
		Query:          "CLOUD-STEP-TWO",
		Opts:           SearchOpts{Limit: 20},
		CurrentDir:     dir,
		CurrentDataDir: dir,
		Now:            now,
	})
	require.NoError(t, err)
	require.Equal(t, CloudOK, resp.Cloud.Status)
	require.Len(t, resp.Results, 1, "one session must show once, not once per source")
	require.Equal(t, SourceLocal, resp.Results[0].Source)
	require.Equal(t, sessionID, resp.Results[0].SessionID)
}

func TestRunCollapsesTheSameCloudRowTwice(t *testing.T) {
	dir := t.TempDir()
	newFixtureWithDir(t, dir)
	now := time.Now()
	server := cloudServer(t, []map[string]any{
		cloudHit("thread-1", "… Step two: CLOUD-STEP-TWO"),
		cloudHit("thread-1", "… Step two: CLOUD-STEP-TWO"),
	})
	t.Setenv("DECA_AGENT_API_BASE_URL", server.URL)
	t.Setenv("DECA_SESSION_ID", "test-session")
	t.Setenv("DECA_API_KEY", "")

	resp, err := Run(t.Context(), Request{
		Query:          "CLOUD-STEP-TWO",
		Opts:           SearchOpts{Limit: 20},
		CurrentDir:     dir,
		CurrentDataDir: dir,
		Now:            now,
	})
	require.NoError(t, err)
	require.Len(t, resp.Results, 1)
}

func TestRunSearchesEveryProjectWhenAllProjectsIsSet(t *testing.T) {
	current := t.TempDir()
	other := t.TempDir()
	global := t.TempDir()
	t.Setenv("CRUSH_GLOBAL_DATA", global)
	t.Setenv("DECA_SESSION_ID", "")
	t.Setenv("DECA_API_KEY", "")

	newFixtureWithDir(t, current)
	f := newFixtureWithDir(t, other)
	now := time.Now()
	f.session(t, "other-1", "Checkout is dead", now)
	f.say(t, "other-1", "m1", message.User, now, text("The checkout button does nothing on Safari."))

	list := map[string]any{"projects": []map[string]any{{
		"path":          "/work/acme",
		"data_dir":      other,
		"last_accessed": now.Format(time.RFC3339),
	}}}
	data, err := json.Marshal(list)
	require.NoError(t, err)
	require.NoError(t, os.WriteFile(filepath.Join(global, "projects.json"), data, 0o600))

	resp, err := Run(t.Context(), Request{
		Query:          "checkout",
		Opts:           SearchOpts{Limit: 20, Sources: []string{SourceLocal}},
		AllProjects:    true,
		CurrentDir:     current,
		CurrentDataDir: current,
		Now:            now,
	})
	require.NoError(t, err)
	require.Equal(t, CloudSkipped, resp.Cloud.Status)
	require.NotEmpty(t, resp.Results, "a session in another project is found")
	require.Equal(t, "acme", resp.Results[0].Project)
}

func TestRunFindsCloudHitsWithAPIKeyAlone(t *testing.T) {
	dir := t.TempDir()
	newFixtureWithDir(t, dir)
	t.Setenv("CRUSH_GLOBAL_CONFIG", t.TempDir())
	t.Setenv("DECA_SESSION_ID", "")
	t.Setenv("DECA_API_KEY", "test-key")
	server := cloudServer(t, []map[string]any{
		cloudHit("5543dcc0-392e-491c-8cb0-e24dcdceec17", "… Step two: deploy to the cloud machine"),
	})
	t.Setenv("DECA_AGENT_API_BASE_URL", server.URL)

	resp, err := Run(t.Context(), Request{
		Query:          "deploy",
		Opts:           SearchOpts{Limit: 20},
		CurrentDir:     dir,
		CurrentDataDir: dir,
		Now:            time.Now(),
	})
	require.NoError(t, err)
	require.Equal(t, CloudOK, resp.Cloud.Status)
	require.Len(t, resp.Results, 1)
	require.Equal(t, SourceCloud, resp.Results[0].Source)
	require.Equal(t, "cloud text", resp.Results[0].PartLabel)
}

func TestRunSaysWhenCloudIsNotSignedIn(t *testing.T) {
	dir := t.TempDir()
	newFixtureWithDir(t, dir)
	t.Setenv("DECA_API_KEY", "")
	t.Setenv("DECA_SESSION_ID", "")
	t.Setenv("CRUSH_GLOBAL_CONFIG", t.TempDir())

	resp, err := Run(t.Context(), Request{
		Query:          "deploy",
		Opts:           SearchOpts{Limit: 20},
		CurrentDir:     dir,
		CurrentDataDir: dir,
		Now:            time.Now(),
	})
	require.NoError(t, err)
	require.Equal(t, CloudUnavailable, resp.Cloud.Status)
	require.Contains(t, resp.Cloud.Detail, "not signed in")
	require.Contains(t, resp.Cloud.Route, "/deca/v1/cloud/sessions")
}

func TestRunCloudErrorKeepsLocalHits(t *testing.T) {
	dir := t.TempDir()
	f := newFixtureWithDir(t, dir)
	now := time.Now()
	f.session(t, "local-1", "Deploy checklist", now)
	f.say(t, "local-1", "m1", message.User, now, text("Run the deploy checklist."))

	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusInternalServerError)
	}))
	t.Cleanup(server.Close)
	t.Setenv("DECA_AGENT_API_BASE_URL", server.URL)
	t.Setenv("DECA_SESSION_ID", "test-session")
	t.Setenv("DECA_API_KEY", "")

	resp, err := Run(t.Context(), Request{
		Query:          "deploy",
		Opts:           SearchOpts{Limit: 20},
		CurrentDir:     dir,
		CurrentDataDir: dir,
		Now:            now,
	})
	require.NoError(t, err)
	require.Equal(t, CloudError, resp.Cloud.Status)
	require.Contains(t, resp.Cloud.Detail, "Cloud sessions: not searched")
	require.Len(t, resp.Results, 1, "a cloud failure does not hide the local hit")
}

// TestRunKeepsTheAppDatabaseOpen guards against search closing the shared,
// reference-counted handle the running UI still owns. The first search used to
// call Close on it, so the next search failed with "sql: database is closed".
func TestRunKeepsTheAppDatabaseOpen(t *testing.T) {
	dir := t.TempDir()
	f := newFixtureWithDir(t, dir)
	now := time.Now()
	f.session(t, "s1", "Deploy checklist", now)
	f.say(t, "s1", "m1", message.User, now, text("Run the deploy checklist for staging."))

	req := Request{
		Query:          "deploy",
		Opts:           SearchOpts{Limit: 20, Sources: []string{SourceLocal}},
		CurrentDir:     dir,
		CurrentDataDir: dir,
		Now:            now,
	}
	for i := range 2 {
		resp, err := Run(t.Context(), req)
		require.NoError(t, err, "search %d must work", i+1)
		require.Len(t, resp.Results, 1, "search %d must find the session", i+1)
	}
	require.NoError(t, f.db.PingContext(t.Context()), "the app's database handle must still be open")
}

// newFixtureWithDir builds a fixture whose database lives in a chosen data
// directory, so one test can search two projects.
func newFixtureWithDir(t *testing.T, dataDir string) *fixture {
	t.Helper()
	t.Cleanup(db.ResetPool)
	conn, err := connectAt(t, dataDir)
	require.NoError(t, err)
	return &fixture{
		ctx: t.Context(),
		db:  conn,
		svc: NewService(conn, nil),
	}
}

func connectAt(t *testing.T, dataDir string) (*sql.DB, error) {
	t.Helper()
	conn, err := db.Connect(context.Background(), dataDir)
	if err != nil {
		return nil, err
	}
	t.Cleanup(func() { _ = db.Release(dataDir) })
	return conn, nil
}
