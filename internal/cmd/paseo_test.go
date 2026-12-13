package cmd

import (
	"encoding/json"
	"os"
	"path/filepath"
	"runtime"
	"testing"

	"github.com/charmbracelet/crush/internal/projects"
	"github.com/stretchr/testify/require"
)

func TestWritePaseoProviderCreatesFreshConfig(t *testing.T) {
	t.Parallel()

	path := filepath.Join(t.TempDir(), "nested", "config.json")
	changed, err := writePaseoProvider(path)
	require.NoError(t, err)
	require.True(t, changed)

	body, err := os.ReadFile(path)
	require.NoError(t, err)
	var config map[string]any
	require.NoError(t, json.Unmarshal(body, &config))
	require.Equal(t, float64(1), config["version"], "a fresh config carries Paseo's schema version")
	require.Equal(t, map[string]any{
		"agents": map[string]any{
			"providers": map[string]any{
				"star": paseoProvider(),
			},
		},
		"daemon": map[string]any{
			"terminalProfiles": []any{paseoTerminalProfile()},
			"relay":            map[string]any{"enabled": false},
		},
		"version": float64(1),
	}, config)

	info, err := os.Stat(path)
	require.NoError(t, err)
	// Windows has no POSIX mode bits: it reports 0666 for a writable file.
	if runtime.GOOS != "windows" {
		require.Equal(t, os.FileMode(0o600), info.Mode().Perm(), "a new config is private")
	}
}

func TestWritePaseoProviderKeepsEverythingElse(t *testing.T) {
	t.Parallel()

	path := filepath.Join(t.TempDir(), "config.json")
	original := `{
  "version": 1,
  "daemon": {"listen": "127.0.0.1:6767", "password": "keep-me"},
  "agents": {
    "providers": {
      "my-agent": {"extends": "acp", "label": "Mine", "command": ["mine", "--acp"]},
      "star": {"extends": "acp", "label": "Star", "command": ["star", "old"]}
    },
    "default": "my-agent"
  },
  "features": {"webUi": {"enabled": true}}
}
`
	require.NoError(t, os.WriteFile(path, []byte(original), 0o640))

	changed, err := writePaseoProvider(path)
	require.NoError(t, err)
	require.True(t, changed, "a stale Star entry is replaced")

	body, err := os.ReadFile(path)
	require.NoError(t, err)
	var config map[string]any
	require.NoError(t, json.Unmarshal(body, &config))

	require.Equal(t, map[string]any{
		"listen":           "127.0.0.1:6767",
		"password":         "keep-me",
		"terminalProfiles": []any{paseoTerminalProfile()},
		"relay":            map[string]any{"enabled": false},
	}, config["daemon"])
	require.Equal(t, true, config["features"].(map[string]any)["webUi"].(map[string]any)["enabled"])
	agents := config["agents"].(map[string]any)
	require.Equal(t, "my-agent", agents["default"])
	providers := agents["providers"].(map[string]any)
	require.Equal(t, map[string]any{"extends": "acp", "label": "Mine", "command": []any{"mine", "--acp"}}, providers["my-agent"])
	require.Equal(t, paseoProvider(), providers["star"])

	info, err := os.Stat(path)
	require.NoError(t, err)
	if runtime.GOOS != "windows" {
		require.Equal(t, os.FileMode(0o640), info.Mode().Perm(), "an existing config keeps its mode")
	}
}

func TestWritePaseoProviderIsIdempotent(t *testing.T) {
	t.Parallel()

	path := filepath.Join(t.TempDir(), "config.json")
	changed, err := writePaseoProvider(path)
	require.NoError(t, err)
	require.True(t, changed)

	first, err := os.ReadFile(path)
	require.NoError(t, err)

	changed, err = writePaseoProvider(path)
	require.NoError(t, err)
	require.False(t, changed, "the second run changes nothing")

	second, err := os.ReadFile(path)
	require.NoError(t, err)
	require.Equal(t, string(first), string(second))
}

func TestPaseoWired(t *testing.T) {
	t.Parallel()

	path := filepath.Join(t.TempDir(), "config.json")
	wired, err := paseoWired(path)
	require.NoError(t, err)
	require.False(t, wired, "a missing config is not wired")

	_, err = writePaseoProvider(path)
	require.NoError(t, err)
	wired, err = paseoWired(path)
	require.NoError(t, err)
	require.True(t, wired)
}

func TestWritePaseoProviderRejectsBrokenConfig(t *testing.T) {
	t.Parallel()

	for name, original := range map[string]string{
		"invalid JSON":            `{"agents": {`,
		"agents is not an object": `{"agents": []}`,
		"providers is not object": `{"agents": {"providers": "mine"}}`,
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			path := filepath.Join(t.TempDir(), "config.json")
			require.NoError(t, os.WriteFile(path, []byte(original), 0o600))

			_, err := writePaseoProvider(path)
			require.Error(t, err)

			body, readErr := os.ReadFile(path)
			require.NoError(t, readErr)
			require.Equal(t, original, string(body), "the config is left alone")
		})
	}
}

func TestWritePaseoProviderKeepsOtherTerminalProfiles(t *testing.T) {
	t.Parallel()

	path := filepath.Join(t.TempDir(), "config.json")
	original := `{
  "version": 1,
  "daemon": {"terminalProfiles": [{"id": "shell", "name": "Shell", "command": "bash"}, {"id": "star-cloud", "name": "Old", "command": "star", "args": ["old"]}]}
}
`
	require.NoError(t, os.WriteFile(path, []byte(original), 0o600))

	changed, err := writePaseoProvider(path)
	require.NoError(t, err)
	require.True(t, changed)

	body, err := os.ReadFile(path)
	require.NoError(t, err)
	var config map[string]any
	require.NoError(t, json.Unmarshal(body, &config))
	profiles := config["daemon"].(map[string]any)["terminalProfiles"].([]any)
	require.Equal(t, []any{
		map[string]any{"id": "shell", "name": "Shell", "command": "bash"},
		paseoTerminalProfile(),
	}, profiles, "another shell stays, the stale Star entry is replaced, ours is written once")
}

func TestPaseoEntryMatchesProvider(t *testing.T) {
	t.Parallel()

	entry := paseoEntry()
	agents := entry["agents"].(map[string]any)
	providers := agents["providers"].(map[string]any)
	require.Equal(t, paseoProvider(), providers[paseoProviderID])
}

func TestPaseoCommandUsesTheLauncherNextToTheCore(t *testing.T) {
	t.Parallel()

	name := "star"
	if runtime.GOOS == "windows" {
		name = "star.exe"
	}

	t.Run("managed layout", func(t *testing.T) {
		t.Parallel()
		bin := t.TempDir()
		launcher := filepath.Join(bin, name)
		require.NoError(t, os.WriteFile(launcher, []byte("launcher"), 0o755))
		core := filepath.Join(bin, "versions", "v0.1.179", coreName())
		require.NoError(t, os.MkdirAll(filepath.Dir(core), 0o755))

		require.Equal(t, []any{launcher, "acp"}, paseoCommandFor(core),
			"Paseo is given the launcher's absolute path, not a PATH lookup")
	})

	t.Run("legacy flat layout", func(t *testing.T) {
		t.Parallel()
		bin := t.TempDir()
		launcher := filepath.Join(bin, name)
		require.NoError(t, os.WriteFile(launcher, []byte("launcher"), 0o755))
		core := filepath.Join(bin, coreName())

		require.Equal(t, []any{launcher, "acp"}, paseoCommandFor(core))
	})

	t.Run("no launcher falls back to the name", func(t *testing.T) {
		t.Parallel()
		core := filepath.Join(t.TempDir(), "versions", "v0.1.179", coreName())
		require.Equal(t, []any{"star", "acp"}, paseoCommandFor(core),
			"a core run outside the install layout keeps the bare name")
	})
}

// The launcher passes its own path, so a launcher installed away from the
// core still gives Paseo an absolute command. Setenv needs a sequential
// test: the parallel tests above resume only after this one returns.
func TestPaseoCommandPrefersTheLauncherPathTheLauncherPassed(t *testing.T) {
	launcher := filepath.Join(t.TempDir(), "star")
	require.NoError(t, os.WriteFile(launcher, []byte("launcher"), 0o755))
	t.Setenv("STAR_LAUNCHER_PATH", launcher)

	core := filepath.Join(t.TempDir(), "versions", "v0.1.179", coreName())
	require.Equal(t, []any{launcher, "acp"}, paseoCommandFor(core))
}

func TestWritePaseoProviderKeepsAWorkingAbsoluteEntry(t *testing.T) {
	t.Parallel()

	require.True(t, paseoBare(paseoProvider()),
		"this test needs the bare fallback: the test binary has no launcher beside it")

	launcher := filepath.Join(t.TempDir(), "star")
	require.NoError(t, os.WriteFile(launcher, []byte("launcher"), 0o755))
	quoted, err := json.Marshal(launcher)
	require.NoError(t, err)
	path := filepath.Join(t.TempDir(), "config.json")
	original := `{"agents":{"providers":{"star":{"extends":"acp","label":"Star","command":[` + string(quoted) + `,"acp"]}}}}`
	require.NoError(t, os.WriteFile(path, []byte(original), 0o600))

	changed, err := writePaseoProvider(path)
	require.NoError(t, err)
	require.True(t, changed, "the cloud terminal profile and the relay default are added")
	wired, err := paseoWired(path)
	require.NoError(t, err)
	require.True(t, wired, "the kept entry counts as wired")

	body, err := os.ReadFile(path)
	require.NoError(t, err)
	var config map[string]any
	require.NoError(t, json.Unmarshal(body, &config))
	providers := config["agents"].(map[string]any)["providers"].(map[string]any)
	var originalConfig map[string]any
	require.NoError(t, json.Unmarshal([]byte(original), &originalConfig))
	wantProvider := originalConfig["agents"].(map[string]any)["providers"].(map[string]any)["star"]
	require.Equal(t, wantProvider, providers["star"], "a bare name never replaces a working path")
	require.Contains(t, string(body), `"relay": {`)
}

func TestWritePaseoProviderKeepsAnEnabledRelay(t *testing.T) {
	t.Parallel()

	path := filepath.Join(t.TempDir(), "config.json")
	original := `{"version":1,"daemon":{"relay":{"enabled":true}}}`
	require.NoError(t, os.WriteFile(path, []byte(original), 0o600))

	changed, err := writePaseoProvider(path)
	require.NoError(t, err)
	require.True(t, changed, "the provider is added")

	body, err := os.ReadFile(path)
	require.NoError(t, err)
	var config map[string]any
	require.NoError(t, json.Unmarshal(body, &config))
	relay := config["daemon"].(map[string]any)["relay"].(map[string]any)
	require.Equal(t, true, relay["enabled"], "a user's relay choice is never undone")
}

// coreName is the core file name this platform ships.
func coreName() string {
	if runtime.GOOS == "windows" {
		return "star-core.exe"
	}
	return "star-core"
}

func TestSeedPaseoProjectsListsStarProjectsOnAFreshHome(t *testing.T) {
	home := t.TempDir()
	dataDir := t.TempDir()
	t.Setenv("CRUSH_GLOBAL_DATA", dataDir)

	repo := filepath.Join(t.TempDir(), "myrepo")
	require.NoError(t, os.MkdirAll(filepath.Join(repo, ".git"), 0o755))
	require.NoError(t, projects.Register(repo, dataDir))

	seeded, err := seedPaseoProjects(home)
	require.NoError(t, err)
	require.Equal(t, 1, seeded)

	var projects []paseoProject
	body, err := os.ReadFile(filepath.Join(home, "projects", "projects.json"))
	require.NoError(t, err)
	require.NoError(t, json.Unmarshal(body, &projects))
	require.Len(t, projects, 1)
	require.Equal(t, repo, projects[0].RootPath)
	require.Equal(t, "git", projects[0].Kind)
	require.Equal(t, "myrepo", projects[0].DisplayName)
	require.Regexp(t, `^prj_[0-9a-f]{16}$`, projects[0].ProjectID)

	var workspaces []paseoWorkspace
	body, err = os.ReadFile(filepath.Join(home, "projects", "workspaces.json"))
	require.NoError(t, err)
	require.NoError(t, json.Unmarshal(body, &workspaces))
	require.Len(t, workspaces, 1)
	require.Equal(t, projects[0].ProjectID, workspaces[0].ProjectID)
	require.Equal(t, "local_checkout", workspaces[0].Kind)

	// A second run must not rewrite the list the user now owns.
	seeded, err = seedPaseoProjects(home)
	require.NoError(t, err)
	require.Zero(t, seeded)
}
