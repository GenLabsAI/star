package cloud

import (
	"os"
	"os/exec"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/require"
)

// TestBootstrapQuotesTheRepoName is the same defect as R3 on the path that
// does not go through a handoff: the generated bootstrap interpolated the
// checkout name inside a double-quoted string, so a name with $(...) ran
// when the script started.
func TestBootstrapQuotesTheRepoName(t *testing.T) {
	t.Parallel()
	start := t.TempDir()
	pwned := filepath.Join(start, "pwned")
	script := GeneratedSetupScript(Repo{
		URL:  "file:///does-not-exist",
		Name: `repo $(touch ` + pwned + `)`,
	}, nil)
	require.Contains(t, script, "star_repo_name='")

	path := filepath.Join(start, "setup.sh")
	require.NoError(t, os.WriteFile(path, []byte(script), 0o755))
	bin := t.TempDir()
	require.NoError(t, os.WriteFile(filepath.Join(bin, "git"), []byte("#!/bin/sh\nexit 1\n"), 0o755))
	cmd := exec.Command("sh", path)
	cmd.Dir = start
	cmd.Env = append(os.Environ(),
		"PATH="+bin+string(os.PathListSeparator)+os.Getenv("PATH"),
		"STAR_WORKSPACE="+start,
		"HOME="+start,
	)
	// The clone fails by design; an injection would have run before it.
	_, _ = cmd.CombinedOutput()

	_, err := os.Stat(pwned)
	require.True(t, os.IsNotExist(err), "the repo directory name was executed as shell")
}
