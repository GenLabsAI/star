//go:build windows

package cmd

import "os"

// cloudTerminalResizeSignals returns no signals: Windows has no SIGWINCH,
// so a resize is not forwarded and the cloud shell keeps its first size.
func cloudTerminalResizeSignals() []os.Signal {
	return nil
}

// cloudTerminalTerminateSignals returns no signals: Windows has no SIGTERM,
// so only os.Interrupt stops the command.
func cloudTerminalTerminateSignals() []os.Signal {
	return nil
}
