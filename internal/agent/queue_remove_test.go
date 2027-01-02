package agent

import (
	"testing"

	"github.com/charmbracelet/crush/internal/message"
	"github.com/stretchr/testify/require"
)

// newQueueRemoveAgent returns an agent whose message queue the test can
// seed directly, without a model or a running turn.
func newQueueRemoveAgent(t *testing.T) (*sessionAgent, string) {
	t.Helper()

	env := testEnv(t)
	a := NewSessionAgent(SessionAgentOptions{
		Cfg:      testConfigStore(),
		Models:   noModels,
		Sessions: env.sessions,
		Messages: env.messages,
	}).(*sessionAgent)
	return a, "queued-session"
}

// TestRemoveQueuedPromptRemovesTheRowTheUserSees pins the edit/remove path
// behind the queue list: the index counts only the prompts QueuedPromptsList
// shows, hidden continuations never shift it, and the rest keep their order.
func TestRemoveQueuedPromptRemovesTheRowTheUserSees(t *testing.T) {
	t.Parallel()

	a, sessionID := newQueueRemoveAgent(t)
	a.messageQueue.Set(sessionID, []SessionAgentCall{
		{SessionID: sessionID, Prompt: "first"},
		{SessionID: sessionID, Prompt: "hidden continuation", HiddenUserMessage: true},
		{SessionID: sessionID, Prompt: "second"},
	})

	prompt, ok := a.RemoveQueuedPrompt(sessionID, 1)
	require.True(t, ok)
	require.Equal(t, "second", prompt, "index 1 names the second prompt the user sees")
	require.Equal(t, []message.QueuedPrompt{{Text: "first"}}, a.QueuedPromptsList(sessionID))

	prompt, ok = a.RemoveQueuedPrompt(sessionID, 5)
	require.False(t, ok, "an index past the queue removes nothing")
	require.Empty(t, prompt)
	require.Equal(t, 2, a.QueuedPrompts(sessionID), "the prompt and the continuation both remain queued")

	prompt, ok = a.RemoveQueuedPrompt(sessionID, 0)
	require.True(t, ok)
	require.Equal(t, "first", prompt)
	require.Equal(t, 1, a.QueuedPrompts(sessionID), "the hidden continuation stays queued")
	require.Empty(t, a.QueuedPromptsList(sessionID))
}

// TestRemoveQueuedPromptWithoutAQueueChangesNothing covers the empty case:
// a late key press after the queue drained must not panic or invent work.
func TestRemoveQueuedPromptWithoutAQueueChangesNothing(t *testing.T) {
	t.Parallel()

	a, sessionID := newQueueRemoveAgent(t)
	prompt, ok := a.RemoveQueuedPrompt(sessionID, 0)
	require.False(t, ok)
	require.Empty(t, prompt)
}
