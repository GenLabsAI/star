package acp

import (
	"bytes"
	"context"
	"encoding/json"
	"strings"
	"sync"
	"testing"
	"time"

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

func TestForkBridgeReportsAForkError(t *testing.T) {
	forker := &fakeForker{err: context.DeadlineExceeded}
	out := &syncBuffer{}
	bridge := newForkBridge(forker, out)

	request := `{"jsonrpc":"2.0","id":9,"method":"session/fork","params":{"sessionId":"source"}}`
	require.True(t, bridge.handleFork([]byte(request)))

	line := waitForLine(t, out, `"id":9`)
	require.Contains(t, line, `-32603`)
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
}

func TestForkSessionRejectsAnUnknownSession(t *testing.T) {
	agent, _ := setupAgentTestEnv(t)

	_, err := agent.ForkSession(t.Context(), "no-such-session")
	require.Error(t, err)
	require.Contains(t, err.Error(), "unknown session")
}
