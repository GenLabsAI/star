package acp

import (
	"bytes"
	"context"
	"encoding/json"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/charmbracelet/crush/internal/fork"
	"github.com/charmbracelet/crush/internal/message"
	"github.com/stretchr/testify/require"
)

// syncBuffer is a bytes.Buffer safe to read while the bridge writes to it.
type syncBuffer struct {
	mu  sync.Mutex
	buf bytes.Buffer
}

func (b *syncBuffer) Write(p []byte) (int, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.buf.Write(p)
}

func (b *syncBuffer) String() string {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.buf.String()
}

// fakeForker records the session it was asked to fork.
type fakeForker struct {
	source string
	err    error
}

func (f *fakeForker) ForkSession(_ context.Context, sourceSessionID string) (string, error) {
	f.source = sourceSessionID
	if f.err != nil {
		return "", f.err
	}
	return "forked-session", nil
}

type forkErrorJSON struct {
	Error struct {
		Code    int    `json:"code"`
		Message string `json:"message"`
	} `json:"error"`
}

func waitForLine(t *testing.T, out *syncBuffer, needle string) string {
	t.Helper()
	deadline := time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) {
		text := out.String()
		for _, line := range strings.Split(text, "\n") {
			if strings.Contains(line, needle) {
				return line
			}
		}
		time.Sleep(5 * time.Millisecond)
	}
	require.Failf(t, "line never appeared", "wanted %q in %q", needle, out.String())
	return ""
}

func decodeForkError(t *testing.T, line string) forkErrorJSON {
	t.Helper()
	var out forkErrorJSON
	require.NoError(t, json.Unmarshal([]byte(line), &out))
	return out
}

func TestForkBridgeAnswersSessionFork(t *testing.T) {
	forker := &fakeForker{}
	out := &syncBuffer{}
	bridge := newForkBridge(forker, out)

	request := `{"jsonrpc":"2.0","id":7,"method":"session/fork","params":{"sessionId":"source","cwd":"/tmp"}}`
	require.True(t, bridge.handleFork([]byte(request)), "the fork request must be handled by the bridge")

	line := waitForLine(t, out, `"id":7`)
	require.Contains(t, line, `"sessionId":"forked-session"`)
	require.Equal(t, "source", forker.source)
}

func TestForkBridgeRejectsAForkWithoutASession(t *testing.T) {
	forker := &fakeForker{}
	out := &syncBuffer{}
	bridge := newForkBridge(forker, out)

	request := `{"jsonrpc":"2.0","id":8,"method":"session/fork","params":{"cwd":"/tmp"}}`
	require.True(t, bridge.handleFork([]byte(request)))

	line := waitForLine(t, out, `"id":8`)
	require.Contains(t, line, `-32602`)
	require.Empty(t, forker.source, "a request without a session must not fork anything")
}

// TestForkBridgeReportsAForkError keeps an internal failure a failure: the
// client is told the fork broke, not that the user asked for something wrong.
func TestForkBridgeReportsAForkError(t *testing.T) {
	forker := &fakeForker{err: context.DeadlineExceeded}
	out := &syncBuffer{}
	bridge := newForkBridge(forker, out)

	request := `{"jsonrpc":"2.0","id":9,"method":"session/fork","params":{"sessionId":"source"}}`
	require.True(t, bridge.handleFork([]byte(request)))

	line := waitForLine(t, out, `"id":9`)
	got := decodeForkError(t, line)
	require.Equal(t, -32603, got.Error.Code)
	require.Contains(t, got.Error.Message, "Failed to fork the conversation:")
}

// TestForkBridgeRefusesInTheSharedWords is the Desktop entry point's table:
// every refusal Star Desktop can receive reads exactly as the terminal's
// notice and `star run --fork`'s error do, because all three get it from
// internal/fork.
func TestForkBridgeRefusesInTheSharedWords(t *testing.T) {
	cases := []struct {
		name    string
		err     error
		message string
	}{
		{
			name:    "the conversation is still running",
			err:     fork.ErrRunning,
			message: "Cannot fork this conversation while it is running. Wait for it to finish, then try again.",
		},
		{
			name:    "the conversation runs on the cloud",
			err:     fork.ErrCloud,
			message: "Cannot fork a conversation that runs on the cloud. Turn cloud mode off, then fork it.",
		},
		{
			name:    "the conversation has no history",
			err:     fork.ErrNoHistory,
			message: "Cannot fork this conversation: it has no messages to fork at yet.",
		},
		{
			name:    "the conversation no longer exists",
			err:     fork.NotFound("gone"),
			message: `Conversation "gone" was not found.`,
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			out := &syncBuffer{}
			bridge := newForkBridge(&fakeForker{err: tc.err}, out)

			request := `{"jsonrpc":"2.0","id":11,"method":"session/fork","params":{"sessionId":"source"}}`
			require.True(t, bridge.handleFork([]byte(request)))

			got := decodeForkError(t, waitForLine(t, out, `"id":11`))
			require.Equal(t, -32602, got.Error.Code,
				"a refusal is the user's answer, not an internal failure")
			require.Equal(t, tc.message, got.Error.Message)
			require.Equal(t, tc.err.Error(), got.Error.Message)
		})
	}
}

func TestForkBridgeForwardsOtherMessages(t *testing.T) {
	bridge := newForkBridge(&fakeForker{}, &syncBuffer{})

	other := `{"jsonrpc":"2.0","id":1,"method":"session/new","params":{"cwd":"/tmp"}}`
	require.False(t, bridge.handleFork([]byte(other)), "only session/fork belongs to the bridge")

	// Run pumps the line into the library's input.
	go bridge.Run(strings.NewReader(other + "\n"))

	buf := make([]byte, 256)
	n, err := bridge.reader().Read(buf)
	require.NoError(t, err)
	require.Equal(t, other+"\n", string(buf[:n]))
}

func TestForkBridgeAdvertisesTheForkCapability(t *testing.T) {
	out := &syncBuffer{}
	bridge := newForkBridge(&fakeForker{}, out)

	initialize := `{"jsonrpc":"2.0","id":0,"result":{"protocolVersion":1,"agentCapabilities":{"loadSession":true}}}`
	_, err := bridge.Write([]byte(initialize))
	require.NoError(t, err)

	var response struct {
		Result struct {
			ProtocolVersion   int `json:"protocolVersion"`
			AgentCapabilities struct {
				LoadSession         bool           `json:"loadSession"`
				SessionCapabilities map[string]any `json:"sessionCapabilities"`
			} `json:"agentCapabilities"`
		} `json:"result"`
	}
	require.NoError(t, json.Unmarshal([]byte(waitForLine(t, out, "sessionCapabilities")), &response))
	require.Equal(t, 1, response.Result.ProtocolVersion)
	require.True(t, response.Result.AgentCapabilities.LoadSession, "other capabilities must survive")
	require.Contains(t, response.Result.AgentCapabilities.SessionCapabilities, "fork")

	// A message that is not an initialize response is written unchanged.
	out2 := &syncBuffer{}
	bridge2 := newForkBridge(&fakeForker{}, out2)
	other := `{"jsonrpc":"2.0","id":3,"result":{"sessionId":"s"}}`
	_, err = bridge2.Write([]byte(other))
	require.NoError(t, err)
	require.Equal(t, other+"\n", out2.String())
}

// TestForkSessionCopiesTheThread runs the Desktop path against a real store
// and checks the shared promise: same history up to the end of the last
// turn, its own ids and title, and a source that has not changed.
func TestForkSessionCopiesTheThread(t *testing.T) {
	agent, application := setupAgentTestEnv(t)

	source, err := application.Sessions.Create(t.Context(), "Checkout retries")
	require.NoError(t, err)
	first, err := application.Messages.Create(t.Context(), source.ID, message.CreateMessageParams{
		Role:  message.User,
		Parts: []message.ContentPart{message.TextContent{Text: "trace the retry"}},
	})
	require.NoError(t, err)
	_, err = application.Messages.Create(t.Context(), source.ID, message.CreateMessageParams{
		Role:  message.Assistant,
		Parts: []message.ContentPart{message.TextContent{Text: "the consumer re-enqueues"}},
	})
	require.NoError(t, err)

	forkedID, err := agent.ForkSession(t.Context(), source.ID)
	require.NoError(t, err)
	require.NotEmpty(t, forkedID)
	require.NotEqual(t, source.ID, forkedID)

	forked, err := application.Sessions.Get(t.Context(), forkedID)
	require.NoError(t, err)
	require.Equal(t, "Fork of Checkout retries", forked.Title)

	copied, err := application.Messages.List(t.Context(), forkedID)
	require.NoError(t, err)
	require.Len(t, copied, 2)
	require.NotEqual(t, first.ID, copied[0].ID, "the copy must have its own ids")

	original, err := application.Messages.List(t.Context(), source.ID)
	require.NoError(t, err)
	require.Len(t, original, 2, "the source must be untouched")

	// The copy continues on its own.
	_, err = application.Messages.Create(t.Context(), forkedID, message.CreateMessageParams{
		Role:  message.User,
		Parts: []message.ContentPart{message.TextContent{Text: "try the other approach"}},
	})
	require.NoError(t, err)
	after, err := application.Messages.List(t.Context(), forkedID)
	require.NoError(t, err)
	require.Len(t, after, 3)
	afterSource, err := application.Messages.List(t.Context(), source.ID)
	require.NoError(t, err)
	require.Len(t, afterSource, 2, "the source keeps its own history")
}

func TestForkSessionRejectsAnUnknownSession(t *testing.T) {
	agent, _ := setupAgentTestEnv(t)

	_, err := agent.ForkSession(t.Context(), "no-such-session")
	require.Error(t, err)
	require.Equal(t, `Conversation "no-such-session" was not found.`, err.Error())
}

func TestForkSessionRejectsASessionWithNoHistory(t *testing.T) {
	agent, application := setupAgentTestEnv(t)

	source, err := application.Sessions.Create(t.Context(), "Empty")
	require.NoError(t, err)

	_, err = agent.ForkSession(t.Context(), source.ID)
	require.Error(t, err)
	require.Equal(t, fork.ErrNoHistory.Error(), err.Error())
}
