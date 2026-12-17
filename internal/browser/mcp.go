package browser

// The browser as an MCP server.
//
// A local turn gets its tools from Star's coordinator, so the local tool in
// internal/agent/tools/browser.go is enough there. A cloud/ACP turn does
// not: its agent is the harness bridge, and the harness assembles the tool
// set itself. The only hand-off Star controls is the MCP server list it
// forwards in ACP session/new.
//
// The CLI this package already drives is itself an MCP server, exposing the
// same verbs over the same session-scoped browser: open, snapshot with
// refs, click, fill, type, press, select, scroll, wait, screenshot, get,
// back, forward, reload, close. Forwarding it therefore keeps one browser
// implementation on the machine and one set of ref/snapshot semantics
// across local and cloud turns, and needs no change to the sealed harness.

const (
	// MCPServerName is the entry name in ACP session/new, and the
	// namespace the cloud agent sees the tools under.
	MCPServerName = "browser"
	// MCPCommand is the command that serves MCP: the same bridge binary
	// the local tool runs. In an orb it ships with the image; elsewhere
	// `npm install -g agent-browser` provides it.
	MCPCommand = DefaultBin
)

// MCPArgs turns the bridge into an MCP stdio server. The core profile is
// the closest match to this package's action surface, and small enough to
// keep the cloud agent's tool list readable. Two known differences: the
// core profile has no upload action (Star's local tool has one; `--tools
// all` adds it along with ~130 more tools), and it splits `wait` into one
// tool per condition rather than a single action with a flag.
func MCPArgs() []string {
	return []string{"mcp", "--tools", "core"}
}
