package model

// Visual states for /memory showing where notes live: synced with the
// account for a repository, and local-only for a folder with no remote.
//
//	go test ./internal/ui/model -run TestMemoryAccountScreenshots -count=1 -v
//	python3 artifacts/render_tui.py --pattern 'tui-memory*.json' artifacts/

import (
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"testing"

	"github.com/charmbracelet/crush/internal/config"
	"github.com/charmbracelet/crush/internal/datadir"
	"github.com/charmbracelet/crush/internal/knowledge"
	"github.com/charmbracelet/crush/internal/ui/dialog"
	"github.com/stretchr/testify/require"
)

func memoryShotSetup(t *testing.T, dir string) func(u *UI) {
	return func(u *UI) {
		u.com.Workspace = &testWorkspace{
			cfg:        &config.Config{Options: &config.Options{}},
			workingDir: dir,
		}
		// Seed notes directly on disk so the shot does not touch the network.
		store := knowledge.NewStoreAt(filepath.Join(datadir.Resolve(dir), knowledge.DirName))
		for name, body := range map[string]string{
			"ci-quirk": "CI runs go test with -count=1; cached results hide failures.",
			"db-port":  "Local Postgres listens on 5433 because 5432 is taken.",
		} {
			_, err := store.Add(name, body)
			require.NoError(t, err)
		}
		u.dialog.OpenDialog(dialog.NewMemory(u.com))
	}
}

func TestMemoryAccountScreenshots(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("XDG_CONFIG_HOME", filepath.Join(home, "config"))
	t.Setenv("XDG_DATA_HOME", filepath.Join(home, "data"))
	t.Setenv("CRUSH_GLOBAL_DATA", filepath.Join(home, "crush.json"))
	// Use a local fake server, never a real account backend.
	fakeAPI := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		http.NotFound(w, nil)
	}))
	t.Cleanup(fakeAPI.Close)
	t.Setenv("DECA_API_KEY", "test-token")
	t.Setenv("DECA_SESSION_ID", "")
	t.Setenv("DECA_AGENT_API_BASE_URL", fakeAPI.URL)

	repoDir := filepath.Join(home, "widget")
	require.NoError(t, os.MkdirAll(repoDir, 0o755))
	runShotGit(t, repoDir, "init")
	runShotGit(t, repoDir, "remote", "add", "origin", "git@github.com:Acme/Widget.git")

	localDir := filepath.Join(home, "plain-folder")
	require.NoError(t, os.MkdirAll(localDir, 0o755))

	dir := TUIShotDir(t)
	shots := []TUIShot{
		{Name: "memory-account-synced-140", Width: 140, Height: 45, Setup: memoryShotSetup(t, repoDir)},
		{Name: "memory-account-local-140", Width: 140, Height: 45, Setup: memoryShotSetup(t, localDir)},
	}
	CaptureTUIShots(t, dir, shots)
}

func runShotGit(t *testing.T, dir string, args ...string) {
	t.Helper()
	cmd := exec.Command("git", append([]string{"-C", dir}, args...)...)
	out, err := cmd.CombinedOutput()
	require.NoError(t, err, string(out))
}
