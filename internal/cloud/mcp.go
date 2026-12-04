package cloud

// MCP server forwarding for cloud runs.
//
// The runner starts a fresh agent, so every MCP server the local Star
// session has must travel with the session. Star sends them in the ACP
// session/new request, where the agent can attach them exactly like the
// local agent does.

// MCPServer is one MCP server in the ACP session/new shape. Values are
// already resolved: the workspace expands $VAR templates before the
// server is forwarded, never on the cloud machine.
type MCPServer struct {
	Name    string
	Type    string // stdio, http, or sse
	Command string
	Args    []string
	Env     map[string]string
	URL     string
	Headers map[string]string
}

// MCPServersPayload converts servers to the JSON ACP expects. A server
// with neither a command nor a URL is skipped: it could never start.
func MCPServersPayload(servers []MCPServer) []map[string]any {
	out := make([]map[string]any, 0, len(servers))
	for _, s := range servers {
		if s.Name == "" {
			continue
		}
		kind := s.Type
		if kind == "" {
			kind = "stdio"
		}
		switch kind {
		case "stdio":
			if s.Command == "" {
				continue
			}
			payload := map[string]any{
				"name":    s.Name,
				"command": s.Command,
				"args":    s.Args,
			}
			if len(s.Env) > 0 {
				payload["env"] = envPairs(s.Env)
			}
			out = append(out, payload)
		case "http", "sse":
			if s.URL == "" {
				continue
			}
			payload := map[string]any{
				"type": kind,
				"name": s.Name,
				"url":  s.URL,
			}
			if len(s.Headers) > 0 {
				payload["headers"] = headerPairs(s.Headers)
			}
			out = append(out, payload)
		}
	}
	return out
}

func envPairs(env map[string]string) []map[string]string {
	pairs := make([]map[string]string, 0, len(env))
	for name, value := range env {
		pairs = append(pairs, map[string]string{"name": name, "value": value})
	}
	return pairs
}

func headerPairs(headers map[string]string) []map[string]string {
	pairs := make([]map[string]string, 0, len(headers))
	for name, value := range headers {
		pairs = append(pairs, map[string]string{"name": name, "value": value})
	}
	return pairs
}
