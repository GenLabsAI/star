package model

import (
	"reflect"
	"testing"

	tea "charm.land/bubbletea/v2"
	"github.com/charmbracelet/crush/internal/agent/notify"
	"github.com/charmbracelet/crush/internal/message"
	"github.com/charmbracelet/crush/internal/pubsub"
	"github.com/charmbracelet/crush/internal/ui/util"
	"github.com/stretchr/testify/require"
)

// queueListUI returns a busy UI with the given server queue shown and the
// expanded queue list focused, the state a user reaches by pressing ctrl+t
// and the right arrow while a turn runs.
func queueListUI(t *testing.T, queued ...string) (*UI, *queueWorkspace) {
	t.Helper()

	m, ws := newQueueUI(t)
	ws.queued = append([]string(nil), queued...)
	fetch(m, ws)
	m.state = uiChat
	m.pills = pillsOpened
	m.pillOpen = pillQueue
	m.focus = uiFocusMain
	return m, ws
}

// statusText runs cmd and returns the status text it reports, if any. It
// descends into batches and sequences (sequenceMsg is unexported).
func statusText(t *testing.T, cmd tea.Cmd) string {
	t.Helper()

	var status string
	var walk func(tea.Cmd)
	walk = func(c tea.Cmd) {
		if c == nil {
			return
		}
		msg := c()
		if info, ok := msg.(util.InfoMsg); ok {
			status = info.Msg
			return
		}
		seq := reflect.ValueOf(msg)
		if seq.IsValid() && seq.Kind() == reflect.Slice {
			for i := range seq.Len() {
				if next, ok := seq.Index(i).Interface().(tea.Cmd); ok {
					walk(next)
				}
			}
		}
	}
	walk(cmd)
	return status
}

func TestQueuedPrompt_RemoveSelectedKeepsOrder(t *testing.T) {
	m, _ := queueListUI(t, "first", "second", "third")

	ok, _ := m.handleQueueListKey(tea.KeyPressMsg{Code: tea.KeyDown})
	require.True(t, ok)
	require.Equal(t, 1, m.queueSelected)

	ok, cmd := m.handleQueueListKey(tea.KeyPressMsg{Code: 'x', Text: "x"})
	require.True(t, ok)
	require.NotNil(t, cmd, "removing a queued prompt asks the agent to drop it")

	removed, ok := cmd().(queuedPromptRemovedMsg)
	require.True(t, ok)
	require.Equal(t, "second", removed.prompt)
	require.False(t, removed.edit)

	_, next := m.Update(removed)
	runCmds(m, next)
	require.Equal(t, []message.QueuedPrompt{{Text: "first"}, {Text: "third"}}, m.promptQueue.Items())
}

func TestQueuedPrompt_EditMovesTextToTheEditor(t *testing.T) {
	m, ws := queueListUI(t, "first", "second")

	ok, cmd := m.handleQueueListKey(tea.KeyPressMsg{Code: 'e', Text: "e"})
	require.True(t, ok)
	removed, ok := cmd().(queuedPromptRemovedMsg)
	require.True(t, ok)
	require.Equal(t, "first", removed.prompt)
	require.True(t, removed.edit)

	_, next := m.Update(removed)
	runCmds(m, next)
	require.Equal(t, []string{"first"}, ws.removed)
	require.Equal(t, "first", m.textarea.Value(), "the text comes back so it can be changed")
	require.Equal(t, uiFocusEditor, m.focus)
	require.Equal(t, []message.QueuedPrompt{{Text: "second"}}, m.promptQueue.Items())
}

func TestQueuedPrompt_QueueKeysOnlyActOnTheQueueList(t *testing.T) {
	m, _ := queueListUI(t, "first")

	m.pills = pillsClosed
	ok, cmd := m.handleQueueListKey(tea.KeyPressMsg{Code: 'x', Text: "x"})
	require.False(t, ok, "a closed pill list leaves x to the chat")
	require.Nil(t, cmd)
}

func TestQueuedPrompt_CancelSaysTheyWereNotSent(t *testing.T) {
	m, _ := queueListUI(t, "next")

	m.isCanceling = true // the second escape press
	require.Contains(t, statusText(t, m.cancelAgent()), "were not sent")
}

func TestQueuedPrompt_FailedTurnSaysTheyStillWait(t *testing.T) {
	m, _ := queueListUI(t, "next")

	_, cmd := m.Update(pubsub.Event[notify.RunComplete]{
		Payload: notify.RunComplete{SessionID: "s1", Error: "boom"},
	})
	require.Contains(t, statusText(t, cmd), "still waiting")
}
