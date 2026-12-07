package memory

import (
	"context"
	"testing"

	"github.com/charmbracelet/crush/internal/message"
	"github.com/stretchr/testify/require"
)

func assistantText(text string) message.Message {
	return message.Message{
		Role:  message.Assistant,
		Parts: []message.ContentPart{message.TextContent{Text: text}},
	}
}

func TestLastTurnReadsOnlyTheFinalTurn(t *testing.T) {
	t.Parallel()

	msgs := []message.Message{
		{Role: message.User, Parts: []message.ContentPart{message.TextContent{Text: "old prompt"}}},
		assistantText("old reply"),
		{Role: message.User, Parts: []message.ContentPart{message.TextContent{Text: "how do I run the tests?"}}},
		{Role: message.Assistant, Parts: []message.ContentPart{
			message.ToolCall{Name: "bash", Input: `{"command":"go test ./internal/memory -count=1"}`},
		}},
		{Role: message.Tool, Parts: []message.ContentPart{
			message.ToolResult{Name: "bash", Content: "ok github.com/x/internal/memory"},
		}},
		assistantText("Run one package at a time: the linker eats 1 GB per package."),
	}

	turn := LastTurn(msgs)
	require.Equal(t, "how do I run the tests?", turn.Prompt)
	require.Contains(t, turn.Reply, "one package at a time")
	require.Len(t, turn.Steps, 1)
	require.Equal(t, "bash", turn.Steps[0].Name)
	require.Contains(t, turn.Steps[0].Result, "ok github.com")
}

func TestTripNeedsWorkAndConsequence(t *testing.T) {
	t.Parallel()

	readOnly := Turn{Steps: []Step{{Name: "view"}, {Name: "grep"}, {Name: "view"}}}
	require.False(t, trip(readOnly), "a turn that only read does not earn a model call")

	short := Turn{Steps: []Step{{Name: "bash"}, {Name: "view"}}}
	require.False(t, trip(short), "too little happened to have learned something")

	failed := Turn{Steps: []Step{{Name: "bash", IsError: true}, {Name: "view"}, {Name: "grep"}}}
	require.False(t, trip(failed), "a failed command taught nothing")

	good := Turn{Steps: []Step{{Name: "bash"}, {Name: "view"}, {Name: "edit"}}}
	require.True(t, trip(good))

	alreadySaved := Turn{Steps: []Step{{Name: "bash"}, {Name: "view"}, {Name: ToolName}}}
	require.False(t, trip(alreadySaved), "the agent already chose what to remember")
}

func TestParseNotesToleratesAFenceOrProse(t *testing.T) {
	t.Parallel()

	for _, raw := range []string{
		`{"notes":[{"name":"a","body":"b"}]}`,
		"```json\n{\"notes\":[{\"name\":\"a\",\"body\":\"b\"}]}\n```",
		"Here is what I kept:\n{\"notes\":[{\"name\":\"a\",\"body\":\"b\"}]}\nDone.",
	} {
		notes, err := parseNotes(raw)
		require.NoError(t, err, raw)
		require.Len(t, notes, 1, raw)
		require.Equal(t, "a", notes[0].Name)
	}

	_, err := parseNotes("nothing to report")
	require.Error(t, err)
}

func TestDuplicateDetectsRestatementAcrossScopes(t *testing.T) {
	t.Parallel()

	stores := newTestStores(t)
	_, err := stores.Save(ScopeRepo, "ci-count", "CI runs go test with -count=1 so cached results are not used.")
	require.NoError(t, err)

	e := NewExtractor(stores, nil, nil)
	reason := e.duplicate(ScopeRepo, "ci-caching", "Go test in CI needs -count=1, cached results hide failures.", false)
	require.Contains(t, reason, "same as existing note ci-count")

	reason = e.duplicate(ScopeRepo, "ci-count", "CI runs go test with -count=1.", false)
	require.Contains(t, reason, "name taken")

	require.Empty(t, e.duplicate(ScopeRepo, "db-port", "Postgres listens on 5433.", false))
}

// fakeMessages serves a fixed transcript, so extraction can run without a
// session service.
type fakeMessages struct {
	message.Service
	msgs []message.Message
}

func (f fakeMessages) List(context.Context, string) ([]message.Message, error) {
	return f.msgs, nil
}

func TestConsiderSavesWhatTheModelKept(t *testing.T) {
	t.Parallel()

	stores := newTestStores(t)
	msgs := fakeMessages{msgs: []message.Message{
		{Role: message.User, Parts: []message.ContentPart{message.TextContent{Text: "why is CI slow?"}}},
		{Role: message.Assistant, Parts: []message.ContentPart{
			message.ToolCall{Name: "bash", Input: `{"command":"go test ./... "}`},
			message.ToolCall{Name: "view", Input: `{"file_path":"Taskfile.yaml"}`},
			message.ToolCall{Name: "edit", Input: `{"file_path":"Taskfile.yaml"}`},
		}},
		assistantText("The suite caches, so -count=1 is what makes it slow."),
	}}

	e := NewExtractor(stores, msgs, nil)
	var prompts []string
	e.call = func(_ context.Context, prompt string) (string, error) {
		prompts = append(prompts, prompt)
		return `{"notes":[{"name":"Test Count Flag","body":"CI keeps cached results unless go test is run with -count=1.","replace":false},{"name":"","body":""}]}`, nil
	}

	result, err := e.Consider(context.Background(), Trigger{SessionID: "s1", MessageID: "m1"})
	require.NoError(t, err)
	require.True(t, result.Considered)
	require.Equal(t, []string{"test-count-flag"}, result.Saved)
	require.NotEmpty(t, result.Dropped, "the empty note is reported, not stored")
	require.Len(t, prompts, 1)
	require.Contains(t, prompts[0], "why is CI slow?", "the digest carries the turn")
	require.Contains(t, prompts[0], "Agent did:")

	_, body, err := stores.Get(ScopeRepo, "test-count-flag")
	require.NoError(t, err)
	require.Contains(t, body, "-count=1")
}

func TestConsiderSkipsCheapTurnsAndRepeats(t *testing.T) {
	t.Parallel()

	stores := newTestStores(t)
	msgs := fakeMessages{msgs: []message.Message{
		{Role: message.User, Parts: []message.ContentPart{message.TextContent{Text: "hello"}}},
		assistantText("hi"),
	}}

	e := NewExtractor(stores, msgs, nil)
	calls := 0
	e.call = func(context.Context, string) (string, error) {
		calls++
		return `{"notes":[]}`, nil
	}

	result, err := e.Consider(context.Background(), Trigger{SessionID: "s1", MessageID: "m1"})
	require.NoError(t, err)
	require.False(t, result.Considered)
	require.Zero(t, calls, "a greeting must not cost a model call")

	failed, err := e.Consider(context.Background(), Trigger{SessionID: "s1", MessageID: "m2", Failed: true})
	require.NoError(t, err)
	require.False(t, failed.Considered)
}

func TestConsiderIsIdempotentPerCompletion(t *testing.T) {
	t.Parallel()

	stores := newTestStores(t)
	msgs := fakeMessages{msgs: []message.Message{
		{Role: message.User, Parts: []message.ContentPart{message.TextContent{Text: "set up the db"}}},
		{Role: message.Assistant, Parts: []message.ContentPart{
			message.ToolCall{Name: "bash", Input: `{}`},
			message.ToolCall{Name: "view", Input: `{}`},
			message.ToolCall{Name: "write", Input: `{}`},
		}},
	}}

	e := NewExtractor(stores, msgs, nil)
	calls := 0
	e.call = func(context.Context, string) (string, error) {
		calls++
		return `{"notes":[]}`, nil
	}

	_, err := e.Consider(context.Background(), Trigger{SessionID: "s1", MessageID: "m1"})
	require.NoError(t, err)
	_, err = e.Consider(context.Background(), Trigger{SessionID: "s1", MessageID: "m1"})
	require.NoError(t, err)
	require.Equal(t, 1, calls, "a repeated completion must not re-extract")

	// A later turn in the same session is a new turn and is considered.
	_, err = e.Consider(context.Background(), Trigger{SessionID: "s1", MessageID: "m2"})
	require.NoError(t, err)
	require.Equal(t, 2, calls)
}
