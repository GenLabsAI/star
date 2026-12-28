package threads

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/stretchr/testify/require"
)

// TestAccountThreadsListsCloudAndTeamThreads proves the account list has the
// account's own cloud and local threads plus the team threads the account may
// see, each once, with its account section filled in. A thread that also
// comes back from a team list is marked with its team, not duplicated.
func TestAccountThreadsListsCloudAndTeamThreads(t *testing.T) {
	t.Parallel()

	mux := http.NewServeMux()
	mux.HandleFunc("/deca/v1/threads", func(w http.ResponseWriter, r *http.Request) {
		require.Equal(t, http.MethodGet, r.Method)
		_ = json.NewEncoder(w).Encode(map[string]any{"threads": []Thread{
			{ID: "own-local", Source: "local", Title: "Own local", Role: "owner"},
			{ID: "own-cloud", Source: "cloud", Title: "Own cloud", Role: "owner"},
			{ID: "own-cloud-in-team", Source: "cloud", Title: "Cloud in team", Role: "owner"},
		}})
	})
	mux.HandleFunc("/deca/v1/teams", func(w http.ResponseWriter, r *http.Request) {
		_ = json.NewEncoder(w).Encode(map[string]any{"teams": []Team{
			{ID: "team-1", Name: "Alpha", Role: "member"},
		}})
	})
	mux.HandleFunc("/deca/v1/teams/team-1/threads", func(w http.ResponseWriter, r *http.Request) {
		_ = json.NewEncoder(w).Encode(map[string]any{"threads": []Thread{
			{ID: "own-cloud-in-team", Source: "cloud", Title: "Cloud in team", Visibility: "public", Role: "member"},
			{ID: "team-public-cloud", Source: "cloud", Title: "Team public cloud", Visibility: "public", Role: "member"},
			{ID: "team-public-local", Source: "local", Title: "Team public local", Visibility: "public", Role: "member"},
			{ID: "team-private-own", Source: "local", Title: "Private mine", Visibility: "private", Role: "owner"},
		}})
	})
	// TeamThreads asks for team projects to add private threads in project
	// keys. Return none so the route's own list is the whole team list.
	mux.HandleFunc("/deca/v1/teams/team-1/projects", func(w http.ResponseWriter, r *http.Request) {
		_ = json.NewEncoder(w).Encode(map[string]any{"projects": []TeamProject{}})
	})
	srv := httptest.NewServer(mux)
	t.Cleanup(srv.Close)

	recorder := NewRecorder(t.TempDir(), "", "box-1")
	recorder.UseClient(NewClient(srv.URL, "sid", ""), testProject)

	got, err := recorder.AccountThreads(context.Background())
	require.NoError(t, err)

	byID := map[string]Thread{}
	for _, thread := range got {
		_, dup := byID[thread.ID]
		require.False(t, dup, "thread %s must appear once", thread.ID)
		byID[thread.ID] = thread
	}
	require.Contains(t, byID, "own-local", "an own local thread joins the account list")
	require.Equal(t, "yours", byID["own-local"].AccountSection)
	require.Contains(t, byID, "own-cloud")
	require.Equal(t, "yours", byID["own-cloud"].AccountSection)

	cloud := byID["own-cloud"]
	require.Equal(t, "cloud", cloud.Source)

	inTeam := byID["own-cloud-in-team"]
	require.Equal(t, "yours", inTeam.AccountSection, "a thread the account owns stays an own thread")
	require.Equal(t, "Alpha", inTeam.TeamName)
	require.Equal(t, "team-1", inTeam.TeamID)

	for _, id := range []string{"team-public-cloud", "team-public-local", "team-private-own"} {
		require.Contains(t, byID, id)
		require.Equal(t, "team", byID[id].AccountSection)
		require.Equal(t, "Alpha", byID[id].TeamName)
		require.Equal(t, "team-1", byID[id].TeamID)
	}
	require.Equal(t, "local", byID["team-public-local"].Source)
	require.Equal(t, "private", byID["team-private-own"].Visibility)
}
