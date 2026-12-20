package cmd

import (
	"fmt"
	"log/slog"

	"github.com/charmbracelet/crush/internal/acp"
	"github.com/charmbracelet/crush/internal/event"
	"github.com/charmbracelet/crush/internal/workspace"
	"github.com/spf13/cobra"
)

var acpCmd = &cobra.Command{
	Use:   "acp",
	Short: "Start Star as an ACP server",
	Long: `Start Star in Agent-Client Protocol mode.

This allows external ACP clients (web, desktop, mobile) to drive Star
over stdio using JSON-RPC. The client sends prompts and receives
streaming updates about agent activity.`,
	RunE: func(cmd *cobra.Command, args []string) error {
		ws, cleanup, err := setupLocalWorkspace(cmd, nil)
		if err != nil {
			return err
		}
		defer cleanup()

		appWs, ok := ws.(*workspace.AppWorkspace)
		if !ok {
			return fmt.Errorf("Wakeups need a local workspace")
		}
		// The ACP loop is long-lived: host the durable wakeup timers.
		if err := appWs.ArmWakeupTimers(commandContext(cmd)); err != nil {
			return err
		}

		appInstance := appWs.App()

		// ACP is a live agent surface: without a coder agent every prompt
		// fails with "agent is not configured", even when a provider is set
		// up. Start it here, the way the TUI and `run` do. A desktop client
		// cannot answer the interactive question tool, so build the headless
		// coordinator.
		if appWs.Config().IsConfigured() {
			if err := appWs.InitCoderAgentNonInteractive(commandContext(cmd)); err != nil {
				slog.Error("Failed to initialize coder agent", "error", err)
			}
		}

		if shouldEnableMetrics(appInstance.Config()) {
			event.Init()
		}

		event.AppInitialized()
		defer event.AppExited()

		server := acp.NewServer(commandContext(cmd))
		defer server.Shutdown()

		agent := acp.NewAgent(appInstance)
		return server.Run(agent)
	},
}
