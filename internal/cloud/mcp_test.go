package cloud

import (
	"testing"

	"github.com/stretchr/testify/require"
)

func TestMCPServersPayload(t *testing.T) {
	t.Parallel()
	payload := MCPServersPayload([]MCPServer{
		{Name: "local", Command: "npx", Args: []string{"-y", "server"}, Env: map[string]string{"TOKEN": "t"}},
		{Name: "remote", Type: "http", URL: "https://mcp.example/mcp", Headers: map[string]string{"Authorization": "Bearer x"}},
		{Name: "sse", Type: "sse", URL: "https://mcp.example/sse"},
		{Name: "broken"},
	})
	require.Len(t, payload, 3)

	local := payload[0]
	require.Equal(t, "local", local["name"])
	require.Equal(t, "npx", local["command"])
	require.Equal(t, []string{"-y", "server"}, local["args"])
	env := local["env"].([]map[string]string)
	require.Len(t, env, 1)
	require.Equal(t, "TOKEN", env[0]["name"])
	require.Equal(t, "t", env[0]["value"])

	remote := payload[1]
	require.Equal(t, "http", remote["type"])
	require.Equal(t, "https://mcp.example/mcp", remote["url"])
	headers := remote["headers"].([]map[string]string)
	require.Len(t, headers, 1)
	require.Equal(t, "Authorization", headers[0]["name"])

	require.Equal(t, "sse", payload[2]["type"])
}
