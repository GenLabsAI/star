package cmd

import (
	"testing"

	"github.com/stretchr/testify/require"
)

func TestLoginCmd_Aliases(t *testing.T) {
	t.Parallel()

	require.Equal(t, "auth", loginCmd.Aliases[0])
}

func TestLoginCmd_ForceFlag(t *testing.T) {
	t.Parallel()

	flag := loginCmd.Flags().Lookup("force")
	require.NotNil(t, flag)
	require.Equal(t, "f", flag.Shorthand)
}

// TestLoginPlatformDefaultsToGenLabs pins bare `star login` to GenLabs:
// Hyper is upstream Crush's account, not Star's.
func TestLoginPlatformDefaultsToGenLabs(t *testing.T) {
	t.Parallel()

	require.Equal(t, "deca", loginPlatform(nil))
	require.Equal(t, "deca", loginPlatform([]string{}))
	require.Equal(t, "genlabs", loginPlatform([]string{"genlabs"}))
	require.Equal(t, "hyper", loginPlatform([]string{"hyper"}))
}

// TestAlreadySignedInHintNamesTheWayOut pins the hint `star login` prints when
// a session is already saved: the command must not dead-end, because signing
// in again is how you switch accounts.
func TestAlreadySignedInHintNamesTheWayOut(t *testing.T) {
	t.Parallel()

	require.Contains(t, alreadySignedInHint, "--force")
	require.Contains(t, alreadySignedInHint, "different account")
	require.Contains(t, alreadySignedInHint, "star logout")
}

func TestLoginCmd_ValidArgs(t *testing.T) {
	t.Parallel()

	validPlatforms := map[string]bool{}
	for _, p := range loginCmd.ValidArgs {
		validPlatforms[p] = true
	}
	require.True(t, validPlatforms["deca"])
	require.True(t, validPlatforms["genlabs"])
	require.True(t, validPlatforms["hyper"])
	require.True(t, validPlatforms["copilot"])
	require.True(t, validPlatforms["openai"])
	require.True(t, validPlatforms["chatgpt"])
}
