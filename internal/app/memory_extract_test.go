package app

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"sync"
	"testing"
	"time"

	"github.com/charmbracelet/crush/internal/memory"
	"github.com/charmbracelet/crush/internal/permission"
	"github.com/stretchr/testify/require"
)

// TestFinishedTurnIsCapturedWithoutAsking drives a real turn that does
// consequential work, then checks that the extractor asked the model
// what was learned and stored the answer, with no memory tool call from
// the agent itself and nothing from the user.
func TestFinishedTurnIsCapturedWithoutAsking(t *testing.T) {
	bashArgs, err := json.Marshal(map[string]string{"command": "cat /etc/hostname"})
	require.NoError(t, err)
	writeArgs, err := json.Marshal(map[string]string{"file_path": "notes.txt", "content": "hello"})
	require.NoError(t, err)
	viewArgs, err := json.Marshal(map[string]string{"file_path": "notes.txt"})
	require.NoError(t, err)

	var (
		mu       sync.Mutex
		step     int
		prompts  []string
		extracts int
	)
	provider := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body, err := io.ReadAll(r.Body)
		if err != nil {
			t.Errorf("read request: %v", err)
			return
		}
		var req memoryRequest
		if err := json.Unmarshal(body, &req); err != nil {
			t.Errorf("decode request: %v", err)
			return
		}

		reply := scriptedDelta{Role: "assistant", Content: "done"}
		finish := "stop"

		switch {
		case bytes.Contains(body, []byte("You maintain durable memory")):
			mu.Lock()
			extracts++
			prompts = append(prompts, lastUserContent(req))
			mu.Unlock()
			reply = scriptedDelta{Role: "assistant", Content: `{"notes":[{"name":"hostname-trap","body":"This box reports its hostname through /etc/hostname, which the sandbox rewrites on boot.","replace":false}]}`}
		case req.offers(memory.ToolName):
			// The turn's own requests, in order: run a command, write a
			// file, read it back, then finish.
			mu.Lock()
			step++
			current := step
			mu.Unlock()
			switch current {
			case 1:
				reply, finish = toolCallReply("bash", bashArgs), "tool_calls"
			case 2:
				reply, finish = toolCallReply("write", writeArgs), "tool_calls"
			case 3:
				reply, finish = toolCallReply("view", viewArgs), "tool_calls"
			}
		}

		w.Header().Set("Content-Type", "text/event-stream")
		if err := streamReply(w, reply, finish); err != nil {
			t.Errorf("stream reply: %v", err)
		}
	}))
	t.Cleanup(provider.Close)

	app := newRunTestApp(t, provider.URL)
	app.Permissions.SetMode(permission.ModeYolo)
	ctx, cancel := context.WithTimeout(t.Context(), 60*time.Second)
	defer cancel()
	require.NoError(t, app.InitCoderAgent(ctx))

	session, err := app.Sessions.Create(ctx, "extract")
	require.NoError(t, err)
	_, err = app.AgentCoordinator.Run(ctx, session.ID, "Check the hostname and write it down.")
	require.NoError(t, err)

	stores := memory.NewStores(app.config.WorkingDir(), app.config.Config().Options.DataDirectory)
	require.Eventually(t, func() bool {
		return stores.Has(memory.ScopeRepo, "hostname-trap")
	}, 10*time.Second, 50*time.Millisecond, "the finished turn should have produced a note")

	_, body, err := stores.Get(memory.ScopeRepo, "hostname-trap")
	require.NoError(t, err)
	require.Contains(t, body, "/etc/hostname")

	mu.Lock()
	defer mu.Unlock()
	require.Equal(t, 1, extracts, "one finished turn means one extraction")
	require.Contains(t, prompts[0], "Check the hostname", "the extractor saw the turn, not a blank prompt")
	require.Contains(t, prompts[0], "Agent did:", "the digest includes what the turn did")
}

// lastUserContent returns the last user message in a request, which is the
// prompt in a tool-free request.
func lastUserContent(req memoryRequest) string {
	for i := len(req.Messages) - 1; i >= 0; i-- {
		if req.Messages[i].Role == "user" {
			return req.Messages[i].Content
		}
	}
	return ""
}

// TestExtractionLeavesOrdinaryTurnsAlone pins the cost gate: a turn that
// only answered a question must not reach a model at all.
func TestExtractionLeavesOrdinaryTurnsAlone(t *testing.T) {
	var (
		mu      sync.Mutex
		extract int
	)
	provider := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body, err := io.ReadAll(r.Body)
		if err != nil {
			t.Errorf("read request: %v", err)
			return
		}
		if bytes.Contains(body, []byte("You maintain durable memory")) {
			mu.Lock()
			extract++
			mu.Unlock()
		}
		w.Header().Set("Content-Type", "text/event-stream")
		if err := streamReply(w, scriptedDelta{Role: "assistant", Content: "4"}, "stop"); err != nil {
			t.Errorf("stream reply: %v", err)
		}
	}))
	t.Cleanup(provider.Close)

	app := newRunTestApp(t, provider.URL)
	ctx, cancel := context.WithTimeout(t.Context(), 60*time.Second)
	defer cancel()
	require.NoError(t, app.InitCoderAgent(ctx))

	session, err := app.Sessions.Create(ctx, "chat")
	require.NoError(t, err)
	_, err = app.AgentCoordinator.Run(ctx, session.ID, "what is 2+2?")
	require.NoError(t, err)

	// Give the extractor's goroutine a chance to run if it were going to.
	time.Sleep(300 * time.Millisecond)
	mu.Lock()
	defer mu.Unlock()
	require.Zero(t, extract, "a question answered in one step is not worth a model call")

	stores := memory.NewStores(app.config.WorkingDir(), app.config.Config().Options.DataDirectory)
	items, err := stores.List()
	require.NoError(t, err)
	require.Empty(t, items)
}
