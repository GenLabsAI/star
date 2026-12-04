package cloud

import (
	"testing"

	"github.com/stretchr/testify/require"
)

// TestAPIBaseURLDefaultsToProd pins the host cloud runs use when nothing is
// configured: a signed-in machine must not be asked for a URL it cannot know.
func TestAPIBaseURLDefaultsToProd(t *testing.T) {
	t.Setenv("DECA_AGENT_API_BASE_URL", "")

	require.Equal(t, "https://api.genlabs.dev", APIBaseURL())
	require.Equal(t, DefaultAPIBaseURL, APIBaseURL())
}

// TestAPIBaseURLHonoursOverride keeps staging, local fakes and self-hosted
// relays working, and normalizes a trailing slash so paths do not double up.
func TestAPIBaseURLHonoursOverride(t *testing.T) {
	t.Setenv("DECA_AGENT_API_BASE_URL", "http://127.0.0.1:8931/")

	require.Equal(t, "http://127.0.0.1:8931", APIBaseURL())
}

// TestRunOptionsFromEnvNeedsNoBaseURL proves cloud mode starts without
// DECA_AGENT_API_BASE_URL: the base defaults, only the sign-in is required.
func TestRunOptionsFromEnvNeedsNoBaseURL(t *testing.T) {
	t.Setenv("DECA_AGENT_API_BASE_URL", "")
	t.Setenv("DECA_API_KEY", "")
	// Keep the GitHub discovery step out of the test machine's helpers.
	t.Setenv("PATH", t.TempDir())
	resetGitTokenCache()
	t.Cleanup(resetGitTokenCache)

	opts, err := RunOptionsFromEnv("model", "provider")
	require.ErrorContains(t, err, "star login")
	require.Equal(t, DefaultAPIBaseURL, opts.BaseURL)

	t.Setenv("DECA_API_KEY", "user-key")
	opts, err = RunOptionsFromEnv("model", "provider")
	require.NoError(t, err)
	require.Equal(t, DefaultAPIBaseURL, opts.BaseURL)
}
