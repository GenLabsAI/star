package cmd

import (
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"

	"github.com/stretchr/testify/require"
)

// The launcher decides whether to show the splash before the core is even
// started, so it has to know which invocations print and exit instead of
// running the TUI. That list is Rust and the commands are Go; a command the
// launcher does not know about keeps taking the alternate screen and swallows
// its own output, which is what `star --version` did before the list existed.
func TestLauncherKnowsEveryOneShotCommand(t *testing.T) {
	t.Parallel()

	source, err := os.ReadFile(filepath.Join("..", "..", "launcher", "src", "main.rs"))
	require.NoError(t, err, "the launcher source is part of this repository")

	const marker = "const ONE_SHOT_COMMANDS: &[&str] = &["
	start := strings.Index(string(source), marker)
	require.GreaterOrEqual(t, start, 0,
		"launcher/src/main.rs no longer defines ONE_SHOT_COMMANDS")

	rest := string(source)[start:]
	end := strings.Index(rest, "];")
	require.GreaterOrEqual(t, end, 0, "the ONE_SHOT_COMMANDS list is unterminated")

	listed := map[string]bool{}
	for _, quoted := range regexp.MustCompile(`"([^"]+)"`).FindAllStringSubmatch(rest[:end], -1) {
		listed[quoted[1]] = true
	}

	for _, command := range rootCmd.Commands() {
		name := command.Name()
		require.True(t, listed[name],
			"the launcher's one-shot list is missing %q: `star %s` would take the alternate screen and hide its output", name, name)
	}
}
