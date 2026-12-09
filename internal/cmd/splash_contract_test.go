package cmd

import (
	"path/filepath"
	"testing"

	"github.com/charmbracelet/crush/internal/splashguard"
	"github.com/stretchr/testify/require"
)

// The splash and the launcher/core handoff are pinned in
// launcher/splash_contract.json. This test is the gate inside the core's own
// test run, so the regression command in launcher/SPLASH_REGRESSIONS.md
// cannot pass while a splash file has been edited without acknowledging the
// contract. See internal/splashguard for the rules and for how to re-pin.
func TestSplashContract(t *testing.T) {
	t.Parallel()

	root, err := filepath.Abs(filepath.Join("..", ".."))
	require.NoError(t, err)
	require.NoError(t, splashguard.Verify(root))
}
