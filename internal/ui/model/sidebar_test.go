package model

import (
	"testing"

	"github.com/charmbracelet/crush/internal/agent"
	"github.com/charmbracelet/crush/internal/config"
	"github.com/charmbracelet/crush/internal/history"
	"github.com/charmbracelet/crush/internal/lsp"
	"github.com/charmbracelet/crush/internal/message"
	"github.com/charmbracelet/crush/internal/session"
	"github.com/charmbracelet/crush/internal/ui/chat"
	"github.com/stretchr/testify/require"
)

// TestSidebarFingerprintCoversRenderedContent pins the inputs the sidebar
// renders but that used to be missing from its cache key. A section that is
// visible on screen must not be able to change while the fingerprint stays
// the same, or the sidebar keeps showing the stale section until some
// unrelated input happens to change.
func TestSidebarFingerprintCoversRenderedContent(t *testing.T) {
	t.Parallel()

	u := newTestUI()
	u.com.Workspace = &testWorkspace{cfg: &config.Config{Options: &config.Options{}}}
	u.session = &session.Session{ID: "session-1", Title: "Fix the sidebar"}
	u.updateLayoutAndSize()

	fingerprint := func() uint64 {
		return u.sidebarFingerprint(u.layout.sidebar.Dx(), u.layout.sidebar.Dy())
	}

	base := fingerprint()

	// The branch is part of the working-directory line.
	u.gitBranch = "feature/sidebar-fix"
	require.NotEqual(t, base, fingerprint(), "the branch shown in the sidebar must be hashed")

	// The subagent section is rendered from the chat items' dispatch state,
	// so a dispatched subagent adds a row to the sidebar.
	beforeSubAgent := fingerprint()
	u.chat.SetMessages(chat.NewAgentToolMessageItem(u.com.Styles, message.ToolCall{
		ID:    "tool-call-1",
		Name:  agent.AgentDispatchToolName,
		Input: `{"label":"audit","prompt":"audit the sidebar"}`,
	}, nil, false))
	require.NotEqual(t, beforeSubAgent, fingerprint(),
		"a dispatched subagent row must be hashed")

	// A configured MCP server is rendered even before it reports state.
	beforeMCP := fingerprint()
	u.com.Workspace.Config().MCP = config.MCPs{"github": {Command: "npx"}}
	require.NotEqual(t, beforeMCP, fingerprint(), "configured MCP servers must be hashed")

	// Diagnostic counts are drawn next to each LSP.
	beforeDiagnostics := fingerprint()
	u.lspDiagnostics = map[string]lsp.DiagnosticCounts{"gopls": {Error: 2}}
	require.NotEqual(t, beforeDiagnostics, fingerprint(), "LSP diagnostic counts must be hashed")

	// Repository-scoped skill overrides hide or re-show rows.
	beforeOverrides := fingerprint()
	u.skillsDisabledOverrides = map[string]bool{"jq": true}
	require.NotEqual(t, beforeOverrides, fingerprint(), "skill overrides must be hashed")

	// Modified files are drawn from their path and diff counts only. A file
	// whose contents change without changing those counts leaves the
	// sidebar identical and must not invalidate its cache — hashing the
	// whole session file would format both versions on every frame.
	u.sessionFiles = []SessionFile{{
		FirstVersion: history.File{Path: "main.go", Content: "a"},
		Additions:    2,
		Deletions:    1,
	}}
	beforeFileContent := fingerprint()
	u.sessionFiles[0].FirstVersion.Content = "different contents"
	u.sessionFiles[0].LatestVersion = history.File{Path: "main.go", Content: "even more"}
	require.Equal(t, beforeFileContent, fingerprint(), "file contents are not rendered")

	u.sessionFiles[0].Additions = 3
	require.NotEqual(t, beforeFileContent, fingerprint(), "file diff counts must be hashed")
}

// TestSidebarClampsOffsetOnCachedRebuild covers the early return in
// updateSidebarScrollState: when the fingerprint matches, the offset still
// has to be clamped against the bounds from the last rebuild. Otherwise a
// resize that left the content shorter can keep the sidebar sliced past the
// end of it.
func TestSidebarClampsOffsetOnCachedRebuild(t *testing.T) {
	t.Parallel()

	u := newTestUI()
	u.com.Workspace = &testWorkspace{cfg: &config.Config{Options: &config.Options{}}}
	u.session = &session.Session{ID: "session-1", Title: "Clamp"}
	u.updateLayoutAndSize()
	u.updateSidebarScrollState()
	require.True(t, u.sidebarSigValid, "the first rebuild must record its fingerprint")

	// Simulate bounds that shrank under a scrolled sidebar while nothing in
	// the fingerprint changed.
	u.sidebarTotalLines = 3
	u.sidebarContentHeight = 10
	u.sidebarOffset = 7

	u.updateSidebarScrollState()
	require.Equal(t, 0, u.sidebarOffset, "a cached rebuild must still clamp the offset")
}
