//go:build !windows

package cmd

import (
	"os"
	"syscall"
)

// cloudTerminalResizeSignals returns the signals that report a terminal
// resize on this platform.
func cloudTerminalResizeSignals() []os.Signal {
	return []os.Signal{syscall.SIGWINCH}
}

// cloudTerminalTerminateSignals returns the signals that ask the command
// to stop on this platform. os.Interrupt is added by the caller.
func cloudTerminalTerminateSignals() []os.Signal {
	return []os.Signal{syscall.SIGTERM}
}
