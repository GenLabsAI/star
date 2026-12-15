package pubsub

import "time"

// MonitorEvent reports the state of a monitor the agent started: the command
// it watches, how long it has run, the output it produced and how it exited.
//
// The TUI renders these on the monitor call's own line in the transcript, so
// a watched command is something Star is doing, not a turn or a message the
// user typed. Nothing here reaches the model: the exit reaches it once, as a
// background job report, which starts a new turn or folds into the running
// one.
type MonitorEvent struct {
	SessionID   string
	ToolCallID  string
	MonitorID   string
	Command     string
	Description string
	// Started is when the command was launched, so a renderer can show
	// how long it has run.
	Started time.Time
	// Done reports that the command has exited.
	Done bool
	// ExitStatus is how the command ended, e.g. "Exit code 1". Empty when
	// the command exited cleanly.
	ExitStatus string
	// Output is the tail of the command's combined output, for the line.
	Output string
}
