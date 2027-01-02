package model

import (
	"context"
	"strings"
	"testing"

	tea "charm.land/bubbletea/v2"
	"github.com/charmbracelet/crush/internal/message"
	"github.com/charmbracelet/crush/internal/ui/util"
	"github.com/stretchr/testify/require"
)

// cloudQueueWorkspace adds the cloud runner capability the cloud submit
// path probes for, so a busy cloud session answers instead of reporting
// that the workspace cannot run cloud turns.
type cloudQueueWorkspace struct {
	*queueWorkspace
	cloudStarted []string
}

func (w *cloudQueueWorkspace) AgentRunCloud(_ context.Context, _, prompt string, _ ...message.Attachment) error {
	w.cloudStarted = append(w.cloudStarted, prompt)
	return nil
}

// TestSubmitHintNamesTheKeys pins what the composer foot says while a turn
// runs: the two submit keys do different things, so the footer names both
// before the user types.
func TestSubmitHintNamesTheKeys(t *testing.T) {
	pinTTLs(t)
	ws := &queueWorkspace{countingWorkspace: &countingWorkspace{ready: true, agentBusy: true}}
	m := newBusyUI(ws.countingWorkspace)
	m.com.Workspace = ws

	// Idle: there is nothing to steer or queue.
	warmCaches(m, false)
	m.probedSession, m.probedSessionBusy = "", false
	require.Empty(t, m.submitHintText())

	// A turn is running: both keys are named.
	warmCaches(m, true)
	m.probedSession, m.probedSessionBusy = "s1", true
	hint := m.submitHintText()
	require.Contains(t, hint, "enter steers")
	require.Contains(t, hint, "alt+enter queues")

	// A cloud turn cannot be steered, and the hint says so instead of
	// offering a key that would be ignored.
	m.setCloudMode("s1", true)
	m.markCloudActive("s1")
	cloudHint := m.submitHintText()
	require.Contains(t, cloudHint, "cannot steer")
	require.NotContains(t, cloudHint, "alt+enter queues")
}

// TestQueueKeyIsAltEnter pins the binding the composer hint names.
func TestQueueKeyIsAltEnter(t *testing.T) {
	t.Parallel()
	require.Equal(t, []string{"alt+enter"}, DefaultKeyMap().Editor.QueueMessage.Keys())
}

// TestPlainSubmitWhileBusySteers covers the default: plain enter behind a
// running turn sends the prompt into that turn and is never shown as
// queued, because it is not waiting behind anything.
func TestPlainSubmitWhileBusySteers(t *testing.T) {
	m, ws := newQueueUI(t)

	batch := m.sendMessage("stop - wrong file")
	require.Zero(t, m.promptQueue.Shown(), "a steered prompt is part of the turn, not queued")

	for _, cmd := range batch().(tea.BatchMsg) {
		if cmd != nil {
			cmd()
		}
	}
	require.Equal(t, []string{"stop - wrong file"}, ws.steered,
		"plain enter must steer the running turn")
	require.Empty(t, ws.queued, "steering must not also queue the message")
}

// TestQueueSubmitWhileBusyQueues covers the explicit action: the queue key
// holds the prompt, and the queue pill shows it.
func TestQueueSubmitWhileBusyQueues(t *testing.T) {
	m, ws := newQueueUI(t)

	batch := m.queueMessage("after this turn, update the changelog")
	require.Equal(t, []message.QueuedPrompt{{Text: "after this turn, update the changelog"}}, m.promptQueue.Items(),
		"a held prompt shows in the queue pill right away")

	for _, cmd := range batch().(tea.BatchMsg) {
		if cmd != nil {
			cmd()
		}
	}
	require.Equal(t, []string{"after this turn, update the changelog"}, ws.held,
		"the queue key must submit a held prompt")
	require.Empty(t, ws.steered, "a queued message must not also steer the running turn")
}

// TestIdleSubmitStartsATurnEitherWay covers a submit with nothing running:
// both keys start the turn, because there is nothing to steer or wait for,
// and neither puts anything in the queue pill.
func TestIdleSubmitStartsATurnEitherWay(t *testing.T) {
	pinTTLs(t)
	ws := &queueWorkspace{countingWorkspace: &countingWorkspace{ready: true}}
	m := newBusyUI(ws.countingWorkspace)
	m.com.Workspace = ws
	warmCaches(m, false)

	idle := func() {
		m.endPendingTurn("s1")
		m.agentBusyCache.set(false)
		m.probedSession, m.probedSessionBusy = "s1", false
	}
	run := func(cmd tea.Cmd) {
		for _, c := range cmd().(tea.BatchMsg) {
			if c != nil {
				c()
			}
		}
	}

	run(m.sendMessage("start"))
	require.Zero(t, m.promptQueue.Shown(), "a turn that starts now is not queued")
	idle()
	run(m.queueMessage("also start"))
	require.Zero(t, m.promptQueue.Shown(), "the queue key on an idle session holds nothing")

	require.Equal(t, []string{"start"}, ws.steered)
	require.Equal(t, []string{"also start"}, ws.held)
}

// TestCloudSubmitWhileRunningSaysItCannotSteer covers the cloud session:
// the runner takes one prompt per turn, so neither key pretends to steer.
func TestCloudSubmitWhileRunningSaysItCannotSteer(t *testing.T) {
	pinTTLs(t)
	ws := &cloudQueueWorkspace{queueWorkspace: &queueWorkspace{
		countingWorkspace: &countingWorkspace{ready: true, agentBusy: true},
	}}
	m := newBusyUI(ws.countingWorkspace)
	m.com.Workspace = ws
	warmCaches(m, true)
	m.probedSession, m.probedSessionBusy = "s1", true
	m.setCloudMode("s1", true)

	msg := m.startCloudSend("another prompt", nil)()
	info, ok := msg.(util.InfoMsg)
	require.True(t, ok, "a cloud turn in flight answers with a status message, not a run")
	require.Contains(t, strings.ToLower(info.Msg), "can't be steered")
	require.Empty(t, ws.steered)
	require.Empty(t, ws.held)
	require.Empty(t, ws.cloudStarted, "nothing is sent to the cloud runner while it is busy")
}
