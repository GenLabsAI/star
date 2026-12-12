package cloud

import (
	"strings"
	"testing"

	"github.com/charmbracelet/crush/internal/message"
	"github.com/stretchr/testify/require"
)

// TestRenderTranscriptCarriesEveryTurn is the issue #41 test in its pure
// form: a thread with N local turns yields a seed with all N turns, in
// order, including the tool call and its result between them.
func TestRenderTranscriptCarriesEveryTurn(t *testing.T) {
	t.Parallel()

	list := []message.Message{
		{Role: message.User, Parts: []message.ContentPart{message.TextContent{Text: "first question"}}},
		{Role: message.Assistant, Parts: []message.ContentPart{
			message.TextContent{Text: "first answer"},
			message.ToolCall{ID: "t1", Name: "bash", Input: `{"command":"ls"}`},
		}},
		{Role: message.Tool, Parts: []message.ContentPart{
			message.ToolResult{ToolCallID: "t1", Name: "bash", Content: "main.go"},
		}},
		{Role: message.User, Parts: []message.ContentPart{message.TextContent{Text: "second question"}}},
		{Role: message.Assistant, Parts: []message.ContentPart{message.TextContent{Text: "second answer"}}},
		{Role: message.User, Parts: []message.ContentPart{message.TextContent{Text: "third question"}}},
	}

	seed, turns := RenderTranscript(list)
	require.Equal(t, 3, turns, "the seed must carry every user turn, not just the last")
	for _, want := range []string{
		"first question", "first answer", `[tool call] bash {"command":"ls"}`, "[tool result] bash: main.go",
		"second question", "second answer", "third question",
	} {
		require.Contains(t, seed, want)
	}
	require.Less(t, strings.Index(seed, "first question"), strings.Index(seed, "second question"))
	require.Less(t, strings.Index(seed, "second question"), strings.Index(seed, "third question"))
	require.Contains(t, seed, "3 user turn(s)")
}

// TestWirePromptCarriesTheTranscriptBeforeTheRequest proves the seed is
// what actually travels: the brief and the new request both follow it.
func TestWirePromptCarriesTheTranscriptBeforeTheRequest(t *testing.T) {
	t.Parallel()

	seed, _ := RenderTranscript([]message.Message{
		{Role: message.User, Parts: []message.ContentPart{message.TextContent{Text: "earlier turn"}}},
		{Role: message.Assistant, Parts: []message.ContentPart{message.TextContent{Text: "earlier reply"}}},
	})
	wire := WirePrompt("new request", RunOptions{Transcript: seed, Repo: Repo{URL: "https://github.com/o/r"}})

	require.Less(t, strings.Index(wire, "earlier turn"), strings.Index(wire, "Cloud workspace brief"))
	require.Less(t, strings.Index(wire, "earlier reply"), strings.Index(wire, "new request"))
	require.Contains(t, wire, "User request:\nnew request")
}

func TestRenderTranscriptEmpty(t *testing.T) {
	t.Parallel()

	seed, turns := RenderTranscript(nil)
	require.Empty(t, seed)
	require.Zero(t, turns)
}
