package config_test

import (
	"encoding/json"
	"testing"

	"github.com/charmbracelet/crush/internal/config"
	"github.com/charmbracelet/crush/internal/permission"
	"github.com/stretchr/testify/require"
)

func TestOptionsDefaultMode(t *testing.T) {
	t.Parallel()

	tests := []struct {
		mode config.DefaultMode
		perm permission.Mode
		plan bool
	}{
		{"", "", false},
		{config.DefaultModePlan, permission.ModePlan, true},
		{config.DefaultModeSysadmin, permission.ModeSysadmin, false},
		{config.DefaultModeYeehaw, permission.ModeYeehaw, false},
	}
	for _, tt := range tests {
		o := &config.Options{DefaultMode: tt.mode}
		require.Equal(t, tt.perm, o.DefaultPermissionMode(), "mode %q", tt.mode)
		require.Equal(t, tt.plan, o.StartsInPlanMode(), "mode %q", tt.mode)
	}

	var nilOpts *config.Options
	require.Equal(t, permission.Mode(""), nilOpts.DefaultPermissionMode())
	require.False(t, nilOpts.StartsInPlanMode())
}

func TestOptionsDefaultModeFromJSON(t *testing.T) {
	t.Parallel()

	var cfg config.Config
	require.NoError(t, json.Unmarshal([]byte(`{"options":{"default_mode":"sysadmin"}}`), &cfg))
	require.Equal(t, config.DefaultModeSysadmin, cfg.Options.DefaultMode)
	require.NoError(t, cfg.ValidateDefaultMode())
}

func TestConfigValidateDefaultMode(t *testing.T) {
	t.Parallel()

	for _, mode := range []config.DefaultMode{"", "plan", "sysadmin", "yeehaw"} {
		cfg := &config.Config{Options: &config.Options{DefaultMode: mode}}
		require.NoError(t, cfg.ValidateDefaultMode(), "mode %q should be valid", mode)
	}

	// normal and yolo are gone: a config that still names one must fail
	// loudly instead of starting in a mode Star no longer has.
	for _, mode := range []config.DefaultMode{"normal", "yolo", "code"} {
		cfg := &config.Config{Options: &config.Options{DefaultMode: mode}}
		err := cfg.ValidateDefaultMode()
		require.Error(t, err, "mode %q must be rejected", mode)
		require.Contains(t, err.Error(), "unknown default mode")
		require.Contains(t, err.Error(), "expected plan, sysadmin, or yeehaw")
	}
}

func TestShellConfigOptionDefaultMode(t *testing.T) {
	store := loadCrushSh(t, `option default-mode plan`)
	require.Equal(t, config.DefaultModePlan, store.Config().Options.DefaultMode)
}

func TestShellConfigOptionDefaultModeRejectsInvalidValue(t *testing.T) {
	_, err := loadCrushShErr(t, `option default-mode bogus`)
	require.Error(t, err)
	require.Contains(t, err.Error(), "expects plan, sysadmin, or yeehaw")
}

func TestShellConfigOptionDefaultModeRejectsRemovedModes(t *testing.T) {
	for _, mode := range []string{"normal", "yolo"} {
		_, err := loadCrushShErr(t, `option default-mode `+mode)
		require.Error(t, err, "removed mode %q must be rejected", mode)
		require.Contains(t, err.Error(), "expects plan, sysadmin, or yeehaw")
	}
}
