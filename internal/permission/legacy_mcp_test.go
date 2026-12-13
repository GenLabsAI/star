package permission_test

import (
	"testing"

	"github.com/charmbracelet/crush/internal/config"
	"github.com/charmbracelet/crush/internal/hooks"
	"github.com/charmbracelet/crush/internal/mcpname"
	"github.com/charmbracelet/crush/internal/permission"
	"github.com/stretchr/testify/require"
)

// Allow-lists written with pre-rename MCP names are upgraded at load and
// still skip the permission hook.
func TestUpgradedLegacyMCPAllowlist(t *testing.T) {
	t.Parallel()

	dir := t.TempDir()
	deny := hooks.NewRunner(hooks.Static(map[string][]config.HookConfig{
		"PermissionRequest": {{Command: `echo '{"decision":"deny"}'`}},
	}), dir, dir)

	allowed := mcpname.UpgradeAllowList([]string{"mcp_docker.io_list:execute"}, []string{"docker.io"})
	s := permission.NewPermissionService(t.TempDir(), allowed, deny)
	ok, err := s.Request(t.Context(), permission.CreatePermissionRequest{
		SessionID:  "s1",
		ToolCallID: "c1",
		ToolName:   mcpname.Tool("docker.io", "list"),
		Action:     "execute",
		Path:       t.TempDir(),
	})
	require.NoError(t, err)
	require.True(t, ok)
}
