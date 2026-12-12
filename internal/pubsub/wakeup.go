package pubsub

import (
	"time"
)

type WakeupEvent struct {
	SessionID  string
	ScheduleID string
	Reason     string
	Prompt     string
	Event      string
	Cloud      bool
	// Hidden runs the wakeup's prompt as a hidden user message: the model
	// reads it, the transcript does not show it as something the user
	// said. Tools use it for results the user never typed.
	Hidden bool
}

type WakeupScheduledEvent struct {
	SessionID  string
	ScheduleID string
	Reason     string
	Prompt     string
	Event      string
	Cloud      bool
	Repeat     string
	EndTime    time.Time
}

type WakeupCanceledEvent struct {
	SessionID string
}
