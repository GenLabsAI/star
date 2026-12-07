package app

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/charmbracelet/crush/internal/memory"
	"github.com/stretchr/testify/require"
)

// memoryRequest is the part of a chat completion request this test reads:
// the system prompt the session started with, whether the model was
// offered the memory tool, and whether it has already read a tool result.
type memoryRequest struct {
	Messages []struct {
		Role    string `json:"role"`
		Content string `json:"content"`
	} `json:"messages"`
	Tools []struct {
		Function struct {
			Name string `json:"name"`
		} `json:"function"`
	} `json:"tools"`
}

func (r memoryRequest) system() string {
	for _, m := range r.Messages {
		if m.Role == "system" {
			return m.Content
		}
	}
	return ""
}

func (r memoryRequest) answersTool() bool {
	return len(r.Messages) > 0 && r.Messages[len(r.Messages)-1].Role == "tool"
}

func (r memoryRequest) offers(name string) bool {
	for _, t := range r.Tools {
		if t.Function.Name == name {
			return true
		}
	}
	return false
}

// TestMemorySurvivesIntoTheNextSession is the whole feature end to end:
// session one tells the agent something worth keeping and it calls the
// memory tool; a new session starts with that note already in its system
// prompt, without the user repeating it.
func TestMemorySurvivesIntoTheNextSession(t *testing.T) {
	saveArgs, err := json.Marshal(memory.ToolParams{
		Action: "save",
		Name:   "ci-runs-tests",
		Body:   "CI runs `go test ./... -count=1`; without -count=1 the cache hides failures.",
	})
	require.NoError(t, err)

	var (
		mu       sync.Mutex
		systems  []string
		saves    int
		replies  []string
		maxCalls = 50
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

		// Only turn requests count: title generation is a separate call
		// with its own system prompt.
		if req.offers(memory.ToolName) {
			mu.Lock()
			systems = append(systems, req.system())
			mu.Unlock()
		}

		reply := scriptedDelta{Role: "assistant", Content: "understood"}
		finish := "stop"
		knows := strings.Contains(req.system(), "ci-runs-tests")

		switch {
		// The post-turn extractor asks a different question with a
		// different system prompt; keep it quiet in this test.
		case bytes.Contains(body, []byte("You maintain durable memory")):
			reply = scriptedDelta{Role: "assistant", Content: `{"notes": []}`}
		case req.answersTool():
			reply = scriptedDelta{Role: "assistant", Content: "Saved that: CI runs go test with -count=1."}
		// A session whose prompt already carries the note answers from
		// memory instead of storing it again.
		case knows:
			reply = scriptedDelta{Role: "assistant", Content: "CI runs go test with -count=1, so the cache cannot hide a failure."}
		case req.offers(memory.ToolName):
			mu.Lock()
			saves++
			mu.Unlock()
			reply, finish = toolCallReply(memory.ToolName, saveArgs), "tool_calls"
		}

		mu.Lock()
		replies = append(replies, reply.Content)
		if len(replies) > maxCalls {
			t.Errorf("provider called too many times")
		}
		mu.Unlock()

		w.Header().Set("Content-Type", "text/event-stream")
		if err := streamReply(w, reply, finish); err != nil {
			t.Errorf("stream reply: %v", err)
		}
	}))
	t.Cleanup(provider.Close)

	app := newRunTestApp(t, provider.URL)
	ctx, cancel := context.WithTimeout(t.Context(), 60*time.Second)
	defer cancel()
	require.NoError(t, app.InitCoderAgent(ctx))

	// Session one: the user states the fact once.
	first, err := app.Sessions.Create(ctx, "first")
	require.NoError(t, err)
	_, err = app.AgentCoordinator.Run(ctx, first.ID, "Remember how CI runs the tests, I keep asking.")
	require.NoError(t, err)

	mu.Lock()
	require.Equal(t, 1, saves, "the agent should have called the memory tool once")
	firstSystem := systems[0]
	mu.Unlock()
	require.NotContains(t, firstSystem, "ci-runs-tests", "session one started with nothing remembered")

	// The note is on disk, where `star knowledge` and a person can read it.
	stores := memory.NewStores(app.config.WorkingDir(), app.config.Config().Options.DataDirectory)
	_, stored, err := stores.Get(memory.ScopeRepo, "ci-runs-tests")
	require.NoError(t, err, "the memory tool should have written the note")
	require.Contains(t, stored, "-count=1")

	// Session two: a fresh session, asking the same question with no
	// reminder of what was stored.
	mu.Lock()
	systems = nil
	saves = 0
	mu.Unlock()

	second, err := app.Sessions.Create(ctx, "second")
	require.NoError(t, err)
	result, err := app.AgentCoordinator.Run(ctx, second.ID, "How does CI run the tests?")
	require.NoError(t, err)
	require.Zero(t, saves, "session two learned it from memory, not from a new save")

	mu.Lock()
	require.NotEmpty(t, systems)
	secondSystem := systems[0]
	mu.Unlock()
	require.Contains(t, secondSystem, "ci-runs-tests", "the note is in the fresh session's system prompt")
	require.Contains(t, secondSystem, "-count=1", "the note's first line is enough to recall the fact")
	require.Contains(t, result.Response.Content.Text(), "-count=1", "the reply is the fact from memory")
}
