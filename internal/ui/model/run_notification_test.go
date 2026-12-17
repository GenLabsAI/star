package model

import (
	"testing"

	tea "charm.land/bubbletea/v2"
	"github.com/charmbracelet/crush/internal/agent/notify"
	"github.com/charmbracelet/crush/internal/attention"
	"github.com/charmbracelet/crush/internal/pubsub"
	"github.com/stretchr/testify/require"
)

// readyForNotification builds a UI that is away from the terminal with a
// recording notifier: the state in which a notice should be sent.
func readyForNotification(t *testing.T) (*UI, *recordingNotifier) {
	t.Helper()
	// The claim and presence files are shared state; keep them in a
	// directory of this test's own.
	t.Setenv("CRUSH_GLOBAL_DATA", t.TempDir())
	m := newBusyUI(&countingWorkspace{ready: true})
	m.caps.ReportFocusEvents = true
	m.notifyWindowFocused = false
	rec := &recordingNotifier{}
	m.notifyBackend = rec
	return m, rec
}

func sendRunComplete(m *UI, rc notify.RunComplete) tea.Cmd {
	_, cmd := m.Update(pubsub.Event[notify.RunComplete]{
		Type:    pubsub.UpdatedEvent,
		Payload: rc,
	})
	return cmd
}

// TestRunCompleteNotifiesOnce pins issue #62's first and third moments: a
// finished run tells the user, and the same end-of-run event reaching the
// handler twice still shows one notice.
func TestRunCompleteNotifiesOnce(t *testing.T) {
	m, rec := readyForNotification(t)
	rc := notify.RunComplete{SessionID: "s1", MessageID: "m1"}

	runCmds(m, sendRunComplete(m, rc))
	require.Len(t, rec.sent, 1)
	require.Contains(t, rec.sent[0].Title, "finished")

	runCmds(m, sendRunComplete(m, rc))
	require.Len(t, rec.sent, 1, "one event, one notice")
}

// TestFailedRunNotifies covers the failure moment: the error reaches the
// notice instead of the run ending in silence.
func TestFailedRunNotifies(t *testing.T) {
	m, rec := readyForNotification(t)
	runCmds(m, sendRunComplete(m, notify.RunComplete{
		SessionID: "s1",
		MessageID: "m1",
		Error:     "provider rejected the API key\nsecond line",
	}))

	require.Len(t, rec.sent, 1)
	require.Contains(t, rec.sent[0].Title, "could not finish")
	require.Contains(t, rec.sent[0].Message, "provider rejected the API key")
	require.NotContains(t, rec.sent[0].Message, "second line", "the notice carries one line")
}

// TestCancelledRunStaysQuiet: the user ended the run, so there is nothing to
// tell them.
func TestCancelledRunStaysQuiet(t *testing.T) {
	m, rec := readyForNotification(t)
	runCmds(m, sendRunComplete(m, notify.RunComplete{SessionID: "s1", MessageID: "m1", Cancelled: true}))
	require.Empty(t, rec.sent)
}

// TestNoNoticeForTheRunYouAreWatching: a focused terminal is the user
// watching, so nothing is sent.
func TestNoNoticeForTheRunYouAreWatching(t *testing.T) {
	m, rec := readyForNotification(t)
	m.notifyWindowFocused = true
	runCmds(m, sendRunComplete(m, notify.RunComplete{SessionID: "s1", MessageID: "m1"}))
	require.Empty(t, rec.sent)
}

// TestDesktopSessionIsNotNotifiedTwice: while Star Desktop shows the session,
// Paseo sends its own notice, so the terminal leaves it alone.
func TestDesktopSessionIsNotNotifiedTwice(t *testing.T) {
	m, rec := readyForNotification(t)
	attention.AnnounceDesktop(attention.Dir(), "s1")

	runCmds(m, sendRunComplete(m, notify.RunComplete{SessionID: "s1", MessageID: "m1"}))
	require.Empty(t, rec.sent)

	// A session the desktop does not show still notifies here.
	runCmds(m, sendRunComplete(m, notify.RunComplete{SessionID: "s2", MessageID: "m2"}))
	require.Len(t, rec.sent, 1)
}

// TestEachTurnNotifies: one notice per turn, not one per session.
func TestEachTurnNotifies(t *testing.T) {
	m, rec := readyForNotification(t)
	runCmds(m, sendRunComplete(m, notify.RunComplete{SessionID: "s1", MessageID: "m1"}))
	runCmds(m, sendRunComplete(m, notify.RunComplete{SessionID: "s1", MessageID: "m2"}))
	require.Len(t, rec.sent, 2)
}
