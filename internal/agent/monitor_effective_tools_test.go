package agent

import (
	"testing"

	"github.com/charmbracelet/crush/internal/agent/tools"
	"github.com/charmbracelet/crush/internal/config"
	"github.com/stretchr/testify/require"
)

// TestCoderAgentCanMonitorBackgroundProcesses is a regression test for
// issue #45: the monitor tool was built for every agent, but
// config.allToolNames omitted "monitor", so effectiveToolNames narrowed it
// out and buildTools dropped the instance. Nothing failed: the tool simply
// never reached the model, so a promise to watch a server could not be kept.
//
// The assertion is on the tool list the agent is actually given, after
// effectiveToolNames and buildTools, not on NewMonitorTool, which always
// built a working tool.
func TestCoderAgentCanMonitorBackgroundProcesses(t *testing.T) {
	t.Parallel()

	coord := newGateTestCoordinator(t, true)

	coderCfg := coord.cfg.Config().Agents[config.AgentCoder]
	require.Contains(t, coord.effectiveToolNames(coderCfg, false), tools.MonitorToolName,
		"monitor is in the coder's configured set but not in its effective set")

	built, err := coord.buildTools(t.Context(), coderCfg, false, func() Model { return Model{} })
	require.NoError(t, err)
	var names []string
	for _, tool := range built {
		names = append(names, tool.Info().Name)
	}
	require.Contains(t, names, tools.MonitorToolName,
		"buildTools dropped monitor, so the agent cannot watch a process it says it will watch")

	// The fix must not widen anything else: the read-only agents still get
	// no monitor, and the tool list is not otherwise leaked.
	for _, name := range []string{config.AgentTask, config.AgentPlan} {
		require.NotContains(t, coord.cfg.Config().Agents[name].AllowedTools, tools.MonitorToolName,
			"%s must not gain monitor", name)
	}
}
