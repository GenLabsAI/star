package workspace

import (
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/charmbracelet/crush/internal/browser"
	"github.com/charmbracelet/crush/internal/cloud"
)

func TestCloudBrowserMCPServersAddsTheBrowser(t *testing.T) {
	t.Parallel()

	servers := cloudBrowserMCPServers(nil, nil)
	require.Len(t, servers, 1)

	entry := servers[0]
	require.Equal(t, browser.MCPServerName, entry.Name)
	require.Equal(t, "stdio", entry.Type)
	require.Equal(t, browser.DefaultBin, entry.Command)
	require.Equal(t, []string{"mcp", "--tools", "core"}, entry.Args)
	require.Empty(t, entry.Env)
}

func TestCloudBrowserMCPServersSkipsDisabledBrowser(t *testing.T) {
	t.Parallel()

	user := []cloud.MCPServer{{Name: "docs", Command: "npx"}}
	servers := cloudBrowserMCPServers(user, []string{"bash", browser.MCPServerName})
	require.Len(t, servers, 1)
	require.Equal(t, "docs", servers[0].Name)

	require.Empty(t, cloudBrowserMCPServers(nil, []string{browser.MCPServerName}))
}

func TestCloudBrowserMCPServersKeepsUserServers(t *testing.T) {
	t.Parallel()

	user := []cloud.MCPServer{
		{Name: "docs", Command: "npx", Args: []string{"-y", "docs-server"}},
		{Name: browser.MCPServerName, Command: "/opt/my-browser-mcp"},
	}
	servers := cloudBrowserMCPServers(user, nil)
	require.Len(t, servers, 2, "a user server named browser must not be duplicated")
	require.Equal(t, "/opt/my-browser-mcp", servers[1].Command)
}

func TestCloudBrowserMCPServersAppendsAfterUserServers(t *testing.T) {
	t.Parallel()

	user := []cloud.MCPServer{{Name: "docs", Command: "npx"}}
	servers := cloudBrowserMCPServers(user, nil)
	require.Len(t, servers, 2)
	require.Equal(t, "docs", servers[0].Name)
	require.Equal(t, browser.MCPServerName, servers[1].Name)
}
