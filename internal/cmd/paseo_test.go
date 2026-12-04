package cmd

import (
	"encoding/json"
	"os"
	"path/filepath"
	"testing"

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
				"star": map[string]any{
					"extends": "acp",
					"label":   "Star",
					"command": []any{"star", "acp"},
				},
			},
		},
		"version": float64(1),
	}, config)

	info, err := os.Stat(path)
	require.NoError(t, err)
	require.Equal(t, os.FileMode(0o600), info.Mode().Perm(), "a new config is private")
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

	require.Equal(t, map[string]any{"listen": "127.0.0.1:6767", "password": "keep-me"}, config["daemon"])
	require.Equal(t, true, config["features"].(map[string]any)["webUi"].(map[string]any)["enabled"])
	agents := config["agents"].(map[string]any)
	require.Equal(t, "my-agent", agents["default"])
	providers := agents["providers"].(map[string]any)
	require.Equal(t, map[string]any{"extends": "acp", "label": "Mine", "command": []any{"mine", "--acp"}}, providers["my-agent"])
	require.Equal(t, map[string]any{
		"extends": "acp",
		"label":   "Star",
		"command": []any{"star", "acp"},
	}, providers["star"])

	info, err := os.Stat(path)
	require.NoError(t, err)
	require.Equal(t, os.FileMode(0o640), info.Mode().Perm(), "an existing config keeps its mode")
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

func TestPaseoEntryMatchesProvider(t *testing.T) {
	t.Parallel()

	entry := paseoEntry()
	agents := entry["agents"].(map[string]any)
	providers := agents["providers"].(map[string]any)
	require.Equal(t, paseoProvider(), providers[paseoProviderID])
}
