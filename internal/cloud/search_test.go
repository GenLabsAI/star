package cloud

import (
	"testing"

	"github.com/stretchr/testify/require"
)

// TestSearchSessionsReportsMissingRoute guards the honest cloud half: the
// account API has no route that searches cloud sessions, so the client says
// so instead of returning an empty list that reads like "no match".
func TestSearchSessionsReportsMissingRoute(t *testing.T) {
	t.Parallel()

	client := NewClient("https://api.invalid", "token", "")
	hits, err := client.SearchSessions(t.Context(), "migration", 10)
	require.Nil(t, hits)
	require.ErrorIs(t, err, ErrNoSessionSearch)
	require.Contains(t, err.Error(), "no cloud session search")
}

func TestSearchSessionsEmptyQueryIsNoRequest(t *testing.T) {
	t.Parallel()

	client := NewClient("https://api.invalid", "token", "")
	hits, err := client.SearchSessions(t.Context(), "   ", 10)
	require.NoError(t, err)
	require.Empty(t, hits)
}

// TestSessionSearchLineNamesTheReason checks the one line a caller prints:
// it must never claim cloud sessions were searched.
func TestSessionSearchLineNamesTheReason(t *testing.T) {
	t.Setenv("DECA_AGENT_API_BASE_URL", "https://api.invalid")
	t.Setenv("DECA_API_KEY", "")
	t.Setenv("DECA_SESSION_ID", "")
	t.Setenv("CRUSH_GLOBAL_CONFIG", t.TempDir())

	require.Contains(t, SessionSearchLine(), "not signed in")

	t.Setenv("DECA_API_KEY", "test-key")
	line := SessionSearchLine()
	require.Contains(t, line, "not searched")
	require.Contains(t, line, "no cloud session search call")
	require.NotContains(t, line, "\n", "the notice is one line")
}
