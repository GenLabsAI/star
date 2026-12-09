package pubsub

import "time"

// MonitorEvent reports the state of a monitor the agent started: the command
// it watches, how long it has run, the output it produced and how it exited.
//
// The TUI renders these as a small toast, so a watched command is something
// Star is doing, not a turn in the transcript. Nothing here reaches the model:
// the model is woken once, on exit, through a hidden wakeup.
type MonitorEvent struct {
	SessionID   string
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
