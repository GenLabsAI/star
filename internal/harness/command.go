package harness

import (
	"os"
	"os/exec"
	"strings"
)

// DefaultBridgePackage pins the ACP adapter this build was tested with, so
// a star release does not silently change harness behaviour under the user.
const DefaultBridgePackage = "@agentclientprotocol/claude-agent-acp@0.117.1"

// CommandEnv overrides the harness process. It is a command line, split on
// spaces, so a user can point star at a warm local install or a wrapper
// script.
const CommandEnv = "STAR_HARNESS_CMD"

// ModeEnv sets the harness permission mode for local runs. Empty keeps the
// adapter's default. "default" asks star's own permission dialog for each
// change, which is what a star user expects.
const ModeEnv = "STAR_HARNESS_MODE"

// Command resolves the harness process command.
func Command() []string {
	if custom := strings.TrimSpace(os.Getenv(CommandEnv)); custom != "" {
		return strings.Fields(custom)
	}
	return []string{"npx", "-y", DefaultBridgePackage}
}

// PermissionMode is the harness session mode star asks for. "default"
// routes each request to star's permission dialog.
func PermissionMode() string {
	if mode, ok := os.LookupEnv(ModeEnv); ok {
		return strings.TrimSpace(mode)
	}
	return "default"
}

// Available reports why the harness cannot start, or nil when it can.
func Available() error {
	command := Command()
	if len(command) == 0 {
		return errNoCommand{}
	}
	if _, err := exec.LookPath(command[0]); err != nil {
		return errCommandMissing{name: command[0]}
	}
	return nil
}

type errNoCommand struct{}

func (errNoCommand) Error() string {
	return "No Claude Code harness command is set (" + CommandEnv + ")"
}

type errCommandMissing struct{ name string }

func (e errCommandMissing) Error() string {
	return "Star could not find `" + e.name + "` on PATH, so it cannot start the Claude Code harness. Install Node.js, or set " + CommandEnv + " to the harness command."
}
