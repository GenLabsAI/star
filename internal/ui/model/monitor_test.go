package model

import (
	"testing"
	"time"

	tea "charm.land/bubbletea/v2"
	"github.com/charmbracelet/crush/internal/pubsub"
	"github.com/charmbracelet/crush/internal/session"
	"github.com/charmbracelet/crush/internal/ui/dialog"
	"github.com/stretchr/testify/require"
)

// TestMonitorToastShowsTheCommandAndLetsYouType pins the issue #45 UI: a
// watched command shows in a toast as something Star is doing, and the
// composer keeps working while it runs, so the user can ask a question
// meanwhile.
func TestMonitorToastShowsTheCommandAndLetsYouType(t *testing.T) {
	t.Parallel()

	u := newFrameTestUI(t)
	u.focus = uiFocusEditor
	u.textarea.Focus()

	started := time.Now().Add(-3 * time.Second)
	_, _ = u.Update(pubsub.Event[pubsub.MonitorEvent]{
		Type: pubsub.CreatedEvent,
		Payload: pubsub.MonitorEvent{
			SessionID: u.currentSessionID(),
			MonitorID: "001",
			Command:   "npm run dev",
			Started:   started,
		},
	})
	require.True(t, u.dialog.ContainsDialog(dialog.MonitorToastID))

	toast, ok := u.dialog.Dialog(dialog.MonitorToastID).(*dialog.MonitorToast)
	require.True(t, ok)
	require.Equal(t, "npm run dev", toast.Command)

	// Typing goes to the composer while the toast is on screen.
	before := u.textarea.Value()
	for _, r := range "hello" {
		_, _ = u.Update(tea.KeyPressMsg{Code: r, Text: string(r)})
	}
	require.Equal(t, before+"hello", u.textarea.Value(),
		"the monitor toast must not take the keyboard")

	// The exit updates the same toast in place.
	_, _ = u.Update(pubsub.Event[pubsub.MonitorEvent]{
		Type: pubsub.UpdatedEvent,
		Payload: pubsub.MonitorEvent{
			MonitorID:  "001",
			Done:       true,
			ExitStatus: "exit status 1",
			Output:     "boom\n",
		},
	})
	require.True(t, toast.Done)
	require.Equal(t, "exit status 1", toast.ExitStatus)
	require.Contains(t, toast.Output, "boom")
}

// TestMonitorToastIgnoresAnotherSession keeps one session's monitor out of
// another session's transcript view.
func TestMonitorToastIgnoresAnotherSession(t *testing.T) {
	t.Parallel()

	u := newFrameTestUI(t)
	u.session = &session.Session{ID: "sess-1"}
	u.focus = uiFocusMain

	_, _ = u.Update(pubsub.Event[pubsub.MonitorEvent]{
		Type: pubsub.CreatedEvent,
		Payload: pubsub.MonitorEvent{
			SessionID: "some-other-session",
			MonitorID: "001",
			Command:   "npm run dev",
			Started:   time.Now(),
		},
	})
	require.False(t, u.dialog.ContainsDialog(dialog.MonitorToastID))
}
