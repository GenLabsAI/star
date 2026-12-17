package agent

import (
	"context"
	"strings"
	"sync"
	"testing"
	"time"

	"charm.land/fantasy"
	"github.com/charmbracelet/crush/internal/message"
	"github.com/stretchr/testify/require"
)

// deliveryModel records the text each tool-using stream call saw, asks for
// one tool call on its first step, and concludes on the steps after it. A
// call without tools is side traffic (title generation), not a step.
type deliveryModel struct {
	fakeLanguageModel
	mu    sync.Mutex
	steps []string
}

func (m *deliveryModel) Stream(_ context.Context, call fantasy.Call) (fantasy.StreamResponse, error) {
	// Title generation carries no tools and is not a step.
	if len(call.Tools) == 0 {
		return func(yield func(fantasy.StreamPart) bool) {
			yield(fantasy.StreamPart{Type: fantasy.StreamPartTypeTextStart, ID: "t"})
			yield(fantasy.StreamPart{Type: fantasy.StreamPartTypeTextDelta, ID: "t", Delta: "title"})
			yield(fantasy.StreamPart{Type: fantasy.StreamPartTypeTextEnd, ID: "t"})
			yield(fantasy.StreamPart{Type: fantasy.StreamPartTypeFinish, FinishReason: fantasy.FinishReasonStop})
		}, nil
	}
	m.mu.Lock()
	m.steps = append(m.steps, requestPromptText(call.Prompt))
	// Ask for a tool on the first two steps, so the turn has a step after
	// the one that folds a prompt in: that is where a forgotten steering
	// instruction would show up.
	tool := len(m.steps) <= 2
	m.mu.Unlock()
	if tool {
		// Ask for the tool so the turn has a second step to fold into.
		return func(yield func(fantasy.StreamPart) bool) {
			if !yield(fantasy.StreamPart{
				Type:          fantasy.StreamPartTypeToolCall,
				ID:            "call-1",
				ToolCallName:  "sleeper",
				ToolCallInput: "{}",
			}) {
				return
			}
			yield(fantasy.StreamPart{Type: fantasy.StreamPartTypeFinish, FinishReason: fantasy.FinishReasonToolCalls})
		}, nil
	}
	return func(yield func(fantasy.StreamPart) bool) {
		yield(fantasy.StreamPart{Type: fantasy.StreamPartTypeTextStart, ID: "d"})
		yield(fantasy.StreamPart{Type: fantasy.StreamPartTypeTextDelta, ID: "d", Delta: "done"})
		yield(fantasy.StreamPart{Type: fantasy.StreamPartTypeTextEnd, ID: "d"})
		yield(fantasy.StreamPart{Type: fantasy.StreamPartTypeFinish, FinishReason: fantasy.FinishReasonStop})
	}, nil
}

// step returns the request text of the n-th tool-using call, or "" when
// the run has not reached it.
func (m *deliveryModel) step(n int) string {
	m.mu.Lock()
	defer m.mu.Unlock()
	if n > len(m.steps) {
		return ""
	}
	return m.steps[n-1]
}

func (m *deliveryModel) stepsSeen() int {
	m.mu.Lock()
	defer m.mu.Unlock()
	return len(m.steps)
}

// gatedTool blocks its only call until the test releases it, which puts the
// test at a real tool boundary: the turn is running and the next step has
// not asked for anything yet.
type gatedTool struct {
	enter chan struct{}
	gate  chan struct{}
	once  sync.Once
}

func (*gatedTool) Info() fantasy.ToolInfo {
	return fantasy.ToolInfo{
		Name:        "sleeper",
		Description: "Waits until the test releases it",
		Parameters:  map[string]any{"type": "object", "properties": map[string]any{}},
	}
}

func (*gatedTool) ProviderOptions() fantasy.ProviderOptions   { return nil }
func (*gatedTool) SetProviderOptions(fantasy.ProviderOptions) {}

func (t *gatedTool) Run(ctx context.Context, _ fantasy.ToolCall) (fantasy.ToolResponse, error) {
	t.once.Do(func() { close(t.enter) })
	select {
	case <-t.gate:
		return fantasy.NewTextResponse("slept"), nil
	case <-ctx.Done():
		return fantasy.ToolResponse{}, ctx.Err()
	}
}

// requestText flattens the text of every part in a request so a test can
// tell which prompt reached a step.
func requestPromptText(prompt fantasy.Prompt) string {
	var out strings.Builder
	for _, msg := range prompt {
		for _, part := range msg.Content {
			if text, ok := part.(fantasy.TextPart); ok {
				out.WriteString(text.Text)
				out.WriteString("\n")
			}
		}
	}
	return out.String()
}

// TestDeliveryFromContextDefaultsToSteer pins the default: a prompt that
// says nothing about delivery steers, which is what every existing caller
// relies on.
func TestDeliveryFromContextDefaultsToSteer(t *testing.T) {
	t.Parallel()

	require.Equal(t, DeliverySteer, DeliveryFromContext(t.Context()))
	require.Equal(t, DeliveryQueue, DeliveryFromContext(WithDelivery(t.Context(), DeliveryQueue)))
	require.Equal(t, "steer", DeliverySteer.String())
	require.Equal(t, "queue", DeliveryQueue.String())
	require.Equal(t, DeliveryQueue, ParseDelivery("queue"))
	require.Equal(t, DeliverySteer, ParseDelivery(""))
	require.Equal(t, DeliverySteer, ParseDelivery("steer"))
}

// TestDrainQueueForStepKeepsExplicitQueues pins the split: a steer call is
// folded into the running turn, an explicit queue request is not.
func TestDrainQueueForStepKeepsExplicitQueues(t *testing.T) {
	t.Parallel()

	a := NewSessionAgent(SessionAgentOptions{Models: noModels}).(*sessionAgent)
	const sessionID = "split"
	a.messageQueue.Set(sessionID, []SessionAgentCall{
		{SessionID: sessionID, Prompt: "steer", Delivery: DeliverySteer},
		{SessionID: sessionID, Prompt: "hold", Delivery: DeliveryQueue},
	})

	fold, canceled := a.drainQueueForStep(sessionID)
	require.Empty(t, canceled)
	require.Len(t, fold, 1, "only the steering prompt is folded into the running turn")
	require.Equal(t, "steer", fold[0].Prompt)

	kept, ok := a.messageQueue.Get(sessionID)
	require.True(t, ok, "an explicit queue request waits for the turn to end")
	require.Len(t, kept, 1)
	require.Equal(t, "hold", kept[0].Prompt)
	require.Equal(t, DeliveryQueue, kept[0].Delivery)
}

// TestSteerAndQueueSplitAtAToolBoundary is the core behavior proof: a
// prompt sent while the turn's tool call is running steers it, so the very
// next step sees it; a prompt sent as a queue request at the same moment
// does not reach that step and runs as its own turn afterwards.
func TestSteerAndQueueSplitAtAToolBoundary(t *testing.T) {
	t.Parallel()

	env := testEnv(t)
	model := &deliveryModel{}
	tool := &gatedTool{enter: make(chan struct{}), gate: make(chan struct{})}
	a := testSessionAgent(env, model, &finishStreamModel{text: "title"}, "", tool).(*sessionAgent)

	sess, err := env.sessions.Create(t.Context(), "steer")
	require.NoError(t, err)

	mainDone := make(chan error, 1)
	go func() {
		_, runErr := a.Run(t.Context(), SessionAgentCall{SessionID: sess.ID, Prompt: "find the bug"})
		mainDone <- runErr
	}()

	select {
	case <-tool.enter:
	case <-time.After(5 * time.Second):
		t.Fatal("the turn never reached the tool call")
	}

	// The turn is running. One prompt steers it, one waits for it to end.
	steer, err := a.Run(t.Context(), SessionAgentCall{
		SessionID: sess.ID,
		Prompt:    "stop, wrong file",
		Delivery:  DeliverySteer,
	})
	require.NoError(t, err)
	require.Nil(t, steer, "a busy-session prompt is accepted into the queue and returns at once")
	held, err := a.Run(t.Context(), SessionAgentCall{
		SessionID: sess.ID,
		Prompt:    "after this turn, update the changelog",
		Delivery:  DeliveryQueue,
	})
	require.NoError(t, err)
	require.Nil(t, held)

	close(tool.gate)
	require.NoError(t, <-mainDone)

	// The held prompt runs as its own turn once the first one ends.
	deadline := time.Now().Add(5 * time.Second)
	for model.stepsSeen() < 4 && time.Now().Before(deadline) {
		time.Sleep(10 * time.Millisecond)
	}
	require.GreaterOrEqual(t, model.stepsSeen(), 4, "the held prompt must run as its own turn")

	second := model.step(2)
	require.Contains(t, second, "stop, wrong file",
		"the steering prompt must reach the step right after the tool boundary")
	require.NotContains(t, second, "after this turn, update the changelog",
		"an explicit queue request must not be folded into the running turn")

	// The step after that ran another tool call. The instruction must still
	// be in the conversation, or the model would forget the correction as
	// soon as it acted on it.
	require.Contains(t, model.step(3), "stop, wrong file",
		"a steered instruction stays in the turn after the step that read it")
	require.NotContains(t, model.step(3), "after this turn, update the changelog",
		"the held prompt waits for the turn to end")

	require.Contains(t, model.step(4), "after this turn, update the changelog",
		"the held prompt runs as its own turn after the first one ends")

	// Nothing is duplicated: each prompt is exactly one user message.
	msgs, err := env.messages.List(t.Context(), sess.ID)
	require.NoError(t, err)
	counts := map[string]int{}
	for _, m := range msgs {
		if m.Role == message.User {
			counts[m.Content().String()]++
		}
	}
	require.Equal(t, 1, counts["find the bug"])
	require.Equal(t, 1, counts["stop, wrong file"], "steering must not duplicate the prompt")
	require.Equal(t, 1, counts["after this turn, update the changelog"],
		"a queued prompt must not also arrive as steering")
	require.Zero(t, a.QueuedPrompts(sess.ID), "the queue drains")
}

// TestSteerAtTheTurnBoundaryIsNotLost covers the race: a steering prompt
// arrives while the turn is running and the turn ends before another step
// can fold it in. The prompt must still run, exactly once, instead of being
// dropped with the ended turn.
func TestSteerAtTheTurnBoundaryIsNotLost(t *testing.T) {
	t.Parallel()

	env := testEnv(t)
	gated := &gatedStreamModel{
		text:    "done",
		gate:    make(chan struct{}),
		entered: make(chan struct{}),
	}
	a := testSessionAgent(env, gated, &finishStreamModel{text: "title"}, "").(*sessionAgent)

	sess, err := env.sessions.Create(t.Context(), "boundary")
	require.NoError(t, err)

	mainDone := make(chan error, 1)
	go func() {
		_, runErr := a.Run(t.Context(), SessionAgentCall{SessionID: sess.ID, Prompt: "start"})
		mainDone <- runErr
	}()
	select {
	case <-gated.entered:
	case <-time.After(5 * time.Second):
		t.Fatal("the turn never started")
	}

	// The turn is running with no further step to fold into: it ends as
	// soon as the gate opens.
	_, err = a.Run(t.Context(), SessionAgentCall{
		SessionID: sess.ID,
		Prompt:    "actually, stop here",
		Delivery:  DeliverySteer,
	})
	require.NoError(t, err)

	close(gated.gate)
	require.NoError(t, <-mainDone)

	deadline := time.Now().Add(5 * time.Second)
	for a.HasActiveTurn(sess.ID) && time.Now().Before(deadline) {
		time.Sleep(10 * time.Millisecond)
	}

	msgs, err := env.messages.List(t.Context(), sess.ID)
	require.NoError(t, err)
	var assistants, seen int
	for _, m := range msgs {
		switch m.Role {
		case message.Assistant:
			assistants++
		case message.User:
			if m.Content().String() == "actually, stop here" {
				seen++
			}
		}
	}
	require.Equal(t, 1, seen, "the steering prompt must land exactly once, not be lost at the boundary")
	require.Equal(t, 2, assistants, "it runs as its own turn once the first one has ended")
	require.Zero(t, a.QueuedPrompts(sess.ID))
}
