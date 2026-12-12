package agent

import (
	"testing"

	"github.com/stretchr/testify/require"
)

// TestCreateUserMessageMarksAutomatedPrompt checks the marking lands on the
// stored text part, so a reloaded session still draws the prompt as
// automated.
func TestCreateUserMessageMarksAutomatedPrompt(t *testing.T) {
	env := testEnv(t)
	sa := testSessionAgent(env, nil, nil, "test prompt")
	agent := sa.(*sessionAgent)

	ctx := t.Context()
	sess, err := env.sessions.Create(ctx, "test")
	require.NoError(t, err)

	msg, err := agent.createUserMessage(ctx, SessionAgentCall{
		SessionID: sess.ID,
		Prompt:    wakeupTestPrompt,
		Automated: true,
	}, "")
	require.NoError(t, err)
	require.True(t, msg.IsAutomated())

	reloaded, err := env.messages.Get(ctx, msg.ID)
	require.NoError(t, err)
	require.True(t, reloaded.IsAutomated(), "the flag must survive the DB round-trip")
	require.Equal(t, wakeupTestPrompt, reloaded.Content().Text, "wording is unchanged")
}

const wakeupTestPrompt = "Wakeup: check the CI result and report back."
