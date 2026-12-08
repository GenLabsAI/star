package cloud

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/coder/websocket"
	"github.com/stretchr/testify/require"
)

// withRunnerWaits shrinks the relay-wait timings so a cold start, a late
// attach and a dead relay can be exercised in milliseconds. The shape is the
// same as production: a short readiness grace, a fast liveness poll, and a
// generous cap that only a stuck runner should ever reach.
func withRunnerWaits(t *testing.T, cap, poll, grace time.Duration) {
	t.Helper()
	oldCap, oldPoll, oldGrace := initCap, initPoll, readyGrace
	initCap, initPoll, readyGrace = cap, poll, grace
	t.Cleanup(func() {
		initCap, initPoll, readyGrace = oldCap, oldPoll, oldGrace
	})
}

// quietWrite sends one relay frame and reports whether it landed. Test relays
// use it instead of writeRelayFrame because a client that gives up closes its
// socket, and a require failure inside a handler goroutine would hide the
// real failure.
func quietWrite(conn *websocket.Conn, v any) bool {
	data, err := json.Marshal(v)
	if err != nil {
		return false
	}
	return conn.Write(context.Background(), websocket.MessageBinary, append([]byte{0x00}, data...)) == nil
}

// quietRead returns the next relay frame, or false once the socket is gone.
func quietRead(conn *websocket.Conn) (map[string]any, bool) {
	for {
		_, data, err := conn.Read(context.Background())
		if err != nil {
			return nil, false
		}
		if len(data) == 0 {
			continue
		}
		if data[0] <= 0x03 {
			data = data[1:]
		}
		if len(data) == 0 {
			continue
		}
		var msg map[string]any
		if err := json.Unmarshal(data, &msg); err != nil {
			continue
		}
		return msg, true
	}
}

// A runner that attaches long after the readiness grace still succeeds: the
// wait lasts as long as the relay is alive instead of expiring on a clock
// started at the dial. The relay drops the handshake sent before the runner
// attached, so the late attach frame must earn a fresh one.
func TestCloudInitWaitsForColdRunnerAttach(t *testing.T) {
	t.Setenv("CRUSH_GLOBAL_DATA", t.TempDir())
	withRunnerWaits(t, 10*time.Second, 50*time.Millisecond, 150*time.Millisecond)

	var (
		mu         sync.Mutex
		handshakes int
	)

	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		conn, err := websocket.Accept(w, r, nil)
		if err != nil {
			return
		}
		defer conn.Close(websocket.StatusNormalClosure, "done")

		// Cold start: the relay is up with nothing attached, so the frames
		// Star writes now never reach a runner. The runner attaches late,
		// well past the readiness grace.
		time.Sleep(600 * time.Millisecond)
		if !quietWrite(conn, map[string]any{"type": "acp_ready", "seq": 1, "epoch": "e1"}) {
			return
		}

		for {
			msg, ok := quietRead(conn)
			if !ok {
				return
			}
			switch msg["method"] {
			case "initialize":
				mu.Lock()
				handshakes++
				n := handshakes
				mu.Unlock()
				if n == 1 {
					// This copy went out before the runner attached, so the
					// relay dropped it. Ignoring it is what a dropped frame
					// looks like from the runner's side.
					continue
				}
				// The runner finishes its setup, then answers.
				time.Sleep(250 * time.Millisecond)
				quietWrite(conn, map[string]any{"jsonrpc": "2.0", "id": 1, "seq": 2, "epoch": "e1", "result": map[string]any{"protocolVersion": 1}})
			case "session/new":
				quietWrite(conn, map[string]any{"jsonrpc": "2.0", "id": 2, "seq": 3, "epoch": "e1", "result": map[string]any{"sessionId": "s"}})
			case "session/prompt":
				quietWrite(conn, textChunk(4, "cold runner is up"))
				quietWrite(conn, map[string]any{"jsonrpc": "2.0", "id": 3, "seq": 5, "epoch": "e1", "result": map[string]any{"stopReason": "end_turn"}})
				return
			}
		}
	}))
	defer server.Close()

	msgs := newFakeMessages()
	turn := newCloudTurn(msgs, "cold-1", RunOptions{DisplayModel: "m", DisplayProvider: "p"})
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()

	relayURL := "ws" + strings.TrimPrefix(server.URL, "http")
	require.NoError(t, NewClient(server.URL, "test", "").relayTurn(ctx, turn, relayURL, PromptBlocks("go", nil)))
	require.Equal(t, "cold runner is up", msgs.assistantText())

	mu.Lock()
	defer mu.Unlock()
	require.Equal(t, 2, handshakes, "the late attach must trigger a fresh handshake")
}

// A relay that dies mid-wait must fail at once with the reason, instead of
// sitting on the backstop or blaming the runner.
func TestCloudInitFailsFastWhenRelayDies(t *testing.T) {
	t.Setenv("CRUSH_GLOBAL_DATA", t.TempDir())
	withRunnerWaits(t, 10*time.Minute, 50*time.Millisecond, 100*time.Millisecond)

	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		conn, err := websocket.Accept(w, r, nil)
		if err != nil {
			return
		}
		// Healthy long enough to accept a handshake, then gone.
		time.Sleep(500 * time.Millisecond)
		_ = conn.Close(websocket.StatusInternalError, "relay fell over")
	}))
	defer server.Close()

	turn := newCloudTurn(newFakeMessages(), "dead-1", RunOptions{})
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()

	start := time.Now()
	err := NewClient(server.URL, "test", "").relayTurn(ctx, turn, "ws"+strings.TrimPrefix(server.URL, "http"), PromptBlocks("x", nil))
	elapsed := time.Since(start)

	require.Error(t, err)
	require.ErrorIs(t, err, errRelayLost)
	require.NotErrorIs(t, err, errInitTimeout, "a dead relay must not be reported as a runner timeout")
	require.Contains(t, err.Error(), "relay connection was lost")
	require.Less(t, elapsed, 3*time.Second, "a dead relay must fail fast, not burn the backstop")
}

// Reaching the backstop has to say which half failed: a runner that never
// attached is a scheduling problem, one that attached and stalled is setup.
func TestCloudInitTimeoutNamesTheFailure(t *testing.T) {
	t.Setenv("CRUSH_GLOBAL_DATA", t.TempDir())
	withRunnerWaits(t, 300*time.Millisecond, 20*time.Millisecond, 50*time.Millisecond)

	cases := []struct {
		name   string
		attach bool
		want   string
	}{
		{name: "never attached", attach: false, want: "never attached"},
		{name: "attached then stalled", attach: true, want: "handshake did not finish"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				conn, err := websocket.Accept(w, r, nil)
				if err != nil {
					return
				}
				defer conn.Close(websocket.StatusNormalClosure, "done")
				if tc.attach {
					quietWrite(conn, map[string]any{"type": "acp_ready", "seq": 1, "epoch": "e1"})
				}
				for {
					if _, ok := quietRead(conn); !ok {
						return
					}
					// Never answer initialize.
				}
			}))
			defer server.Close()

			turn := newCloudTurn(newFakeMessages(), "stuck-1", RunOptions{})
			ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
			defer cancel()

			err := NewClient(server.URL, "test", "").relayTurn(ctx, turn, "ws"+strings.TrimPrefix(server.URL, "http"), PromptBlocks("x", nil))
			require.Error(t, err)
			require.ErrorIs(t, err, errInitTimeout)
			require.NotErrorIs(t, err, errRelayLost)
			require.Contains(t, err.Error(), tc.want)
		})
	}
}

// The reused-runner retry must survive the new wait, and the replacement
// runner must still receive the git credential: a retry without it is a
// session that cannot push its work.
func TestCloudRetryKeepsGitCredentialForReusedRunner(t *testing.T) {
	t.Setenv("CRUSH_GLOBAL_DATA", t.TempDir())
	withRunnerWaits(t, 500*time.Millisecond, 20*time.Millisecond, 250*time.Millisecond)

	const gitToken = "ghs_retry_must_carry_this"

	var (
		mu          sync.Mutex
		creates     []map[string]any
		deleted     []string
		connects    int
		relayTokens []string
	)

	relay := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		conn, err := websocket.Accept(w, r, nil)
		if err != nil {
			return
		}
		defer conn.Close(websocket.StatusNormalClosure, "done")

		mu.Lock()
		connects++
		attempt := connects
		mu.Unlock()

		if !quietWrite(conn, map[string]any{"type": "acp_ready", "seq": 1, "epoch": "e1"}) {
			return
		}
		for {
			msg, ok := quietRead(conn)
			if !ok {
				return
			}
			if msg["type"] == "acp_init" {
				mu.Lock()
				if tok, _ := msg["git_token"].(string); tok != "" {
					relayTokens = append(relayTokens, tok)
				}
				mu.Unlock()
				continue
			}
			if attempt == 1 {
				// A corpse: the server believed it live, but it never
				// answers initialize.
				continue
			}
			switch msg["method"] {
			case "initialize":
				quietWrite(conn, map[string]any{"jsonrpc": "2.0", "id": 1, "seq": 2, "epoch": "e1", "result": map[string]any{"protocolVersion": 1}})
			case "session/new":
				quietWrite(conn, map[string]any{"jsonrpc": "2.0", "id": 2, "seq": 3, "epoch": "e1", "result": map[string]any{"sessionId": "s"}})
			case "session/prompt":
				quietWrite(conn, textChunk(4, "retried on a fresh runner"))
				quietWrite(conn, map[string]any{"jsonrpc": "2.0", "id": 3, "seq": 5, "epoch": "e1", "result": map[string]any{"stopReason": "end_turn"}})
				return
			}
		}
	}))
	defer relay.Close()

	api := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case r.Method == http.MethodPost && r.URL.Path == "/deca/v1/cloud/acp/session":
			var payload map[string]any
			_ = json.NewDecoder(r.Body).Decode(&payload)
			mu.Lock()
			creates = append(creates, payload)
			n := len(creates)
			mu.Unlock()
			sessionID, reused := "s1", true
			if n > 1 {
				sessionID, reused = "s2", false
			}
			_ = json.NewEncoder(w).Encode(map[string]any{
				"session_id": sessionID,
				"relay_url":  "ws" + strings.TrimPrefix(relay.URL, "http"),
				"reused":     reused,
			})
		case r.Method == http.MethodDelete:
			mu.Lock()
			deleted = append(deleted, r.URL.Path)
			mu.Unlock()
			w.WriteHeader(http.StatusOK)
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	defer api.Close()

	msgs := newFakeMessages()
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()

	opts := RunOptions{
		BaseURL:         api.URL,
		UserToken:       "token",
		DisplayModel:    "deca",
		DisplayProvider: "Deca",
		Model:           "model",
		ModelBaseURL:    "https://model.invalid",
		ModelAPIKey:     "key",
		GitToken:        gitToken,
		Repo:            Repo{URL: "https://github.com/GenLabsAI/star", Branch: "main"},
	}
	require.NoError(t, NewClient(api.URL, "token", "").RunCloudSession(ctx, msgs, nil, "chat-1", "do the work", nil, opts))
	require.Contains(t, msgs.assistantText(), "retried on a fresh runner")

	mu.Lock()
	defer mu.Unlock()
	require.Len(t, creates, 2, "a reused runner that timed out must be replaced once")
	require.Equal(t, "chat-1", creates[0]["chat_session_id"])
	require.Equal(t, "chat-1", creates[1]["chat_session_id"])
	require.Equal(t, []string{"/deca/v1/terminal/session/s1"}, deleted)
	require.Equal(t, 2, connects)
	require.Len(t, relayTokens, 2, "both attempts must carry the git credential")
	for _, tok := range relayTokens {
		require.Equal(t, gitToken, tok)
	}
}
