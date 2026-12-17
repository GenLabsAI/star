package pubsub

import "time"

// MonitorEvent reports the state of a monitor the agent started: the command
// it watches, how long it has run, the output it produced and how it exited.
//
// The TUI updates the monitor's line in the transcript from these events, so
// a watched command reads as something Star is doing. Nothing here reaches
// the model: the model is woken once, on exit, by the job report.
type MonitorEvent struct {
	SessionID string
	// ToolCallID is the monitor tool call the line belongs to.
	ToolCallID  string
	MonitorID   string
	Command     string
	Description string
	// Started is when the command was launched, so a renderer can show
	// how long it has run.
	Started time.Time
	// Done reports that the command has exited.
	Done bool
	// ExitStatus is the exit error, e.g. "exit status 1". Empty when the
	// command exited cleanly.
	ExitStatus string
	// Output is the tail of the command's combined output, for the toast.
	Output string
}
