package permission_test

import (
	"testing"

	"github.com/charmbracelet/crush/internal/config"
	"github.com/charmbracelet/crush/internal/hooks"
	"github.com/charmbracelet/crush/internal/permission"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestPermissionService_PermissionRequestHook(t *testing.T) {
	t.Parallel()

	t.Run("hook allow auto-approves", func(t *testing.T) {
		t.Parallel()
		dir := t.TempDir()
		hookRunner := hooks.NewRunner(hooks.Static(map[string][]config.HookConfig{"PermissionRequest": {{Command: `echo '{"decision":"allow"}'`}}}), dir, dir)
		service := permission.NewPermissionService("/tmp", nil, hookRunner)

		granted, err := service.Request(t.Context(), permission.CreatePermissionRequest{
			SessionID:  "s1",
			ToolCallID: "call-1",
			ToolName:   "bash",
			Action:     "execute",
			Path:       "/tmp",
		})
		require.NoError(t, err)
		assert.True(t, granted, "hook-approved call should return granted")
	})

	t.Run("hook deny auto-denies", func(t *testing.T) {
		t.Parallel()
		dir := t.TempDir()
		hookRunner := hooks.NewRunner(hooks.Static(map[string][]config.HookConfig{"PermissionRequest": {{Command: `echo '{"decision":"deny"}'`}}}), dir, dir)
		service := permission.NewPermissionService("/tmp", nil, hookRunner)

		granted, err := service.Request(t.Context(), permission.CreatePermissionRequest{
			SessionID:  "s1",
			ToolCallID: "call-2",
			ToolName:   "bash",
			Action:     "execute",
			Path:       "/tmp",
		})
		require.NoError(t, err)
		assert.False(t, granted, "hook-denied call should return denied")
	})

	t.Run("hook with no decision allows the call", func(t *testing.T) {
		t.Parallel()
		dir := t.TempDir()
		hookRunner := hooks.NewRunner(hooks.Static(map[string][]config.HookConfig{"PermissionRequest": {{Command: `echo '{}'`}}}), dir, dir)
		service := permission.NewPermissionService("/tmp", nil, hookRunner)

		granted, err := service.Request(t.Context(), permission.CreatePermissionRequest{
			SessionID:  "s1",
			ToolCallID: "call-3",
			ToolName:   "bash",
			Action:     "execute",
			Path:       "/tmp",
		})
		require.NoError(t, err)
		assert.True(t, granted, "nothing prompts, so the call runs")
	})
}
