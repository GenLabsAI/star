package cloud

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
)

func TestHubStateQuestionAndErrors(t *testing.T) {
	t.Parallel()
	mux := http.NewServeMux()
	mux.HandleFunc("/deca/v1/threads/t1/state", func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte(`{"thread_id":"t1","run_id":"r1","state":"waiting","run_state":"waiting","live":true,"attached":true,"steering_supported":true,"pending_question":{"question_id":"q1","method":"session/request_permission","prompt":"Run echo?","options":[{"option_id":"allow_once","name":"Allow once","kind":"allow_once"},{"option_id":"reject_once","name":"Reject","kind":"reject_once"}]},"queued_prompts":[{"id":"p1","text":"next","actor":{"user_id":"u@example.com"}}]}`))
	})
	mux.HandleFunc("/deca/v1/threads/t1/question", func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte(`{"thread_id":"t1","run_id":"r1","state":"waiting","question":{"question_id":"q1","method":"session/request_permission","prompt":"Run echo?"}}`))
	})
	mux.HandleFunc("/deca/v1/threads/unauth/state", func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusUnauthorized)
		_, _ = w.Write([]byte(`{"error":"Unauthorized"}`))
	})
	mux.HandleFunc("/deca/v1/threads/missing/state", func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusNotFound)
		_, _ = w.Write([]byte(`{"error":"not found"}`))
	})
	mux.HandleFunc("/deca/v1/threads/t1/steer", func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusNotImplemented)
		_, _ = w.Write([]byte(`{"error":"runner does not support steering"}`))
	})
	srv := httptest.NewServer(mux)
	defer srv.Close()
	c := NewClient(srv.URL, "test-key", "")

	state, err := c.HubThreadState(context.Background(), "t1")
	require.NoError(t, err)
	require.Equal(t, "waiting", state.State)
	require.True(t, state.Live)
	require.True(t, state.Attached)
	require.True(t, state.SteeringSupported)
	require.Len(t, state.QueuedPrompts, 1)
	q := ParseHubQuestion(state.PendingQuestion)
	require.NotNil(t, q)
	require.Equal(t, "q1", q.ID)
	require.Equal(t, "session/request_permission", q.Method)
	require.Equal(t, "Run echo?", q.Prompt)
	require.Len(t, q.Options, 2)
	require.Equal(t, "Allow once", q.Options[0].Label)

	info, err := c.HubGetQuestion(context.Background(), "t1")
	require.NoError(t, err)
	require.NotNil(t, info.Pending())
	require.Equal(t, "q1", ParseHubQuestion(info.Pending()).ID)

	_, err = c.HubThreadState(context.Background(), "unauth")
	require.ErrorContains(t, err, "Sign in to use cloud threads")
	require.ErrorContains(t, err, "HTTP 401")

	_, err = c.HubThreadState(context.Background(), "missing")
	require.ErrorContains(t, err, "no such cloud thread or run")
	require.ErrorContains(t, err, "HTTP 404")

	_, err = c.HubSteer(context.Background(), "t1", "hurry")
	require.ErrorContains(t, err, "does not support that action")
	require.ErrorContains(t, err, "HTTP 501")
}

func TestHubActionsAndAnswerMapping(t *testing.T) {
	t.Parallel()
	var mu sync.Mutex
	requests := map[string]map[string]any{}
	mux := http.NewServeMux()
	record := func(name string, reply string, status int) http.HandlerFunc {
		return func(w http.ResponseWriter, r *http.Request) {
			var body map[string]any
			_ = json.NewDecoder(r.Body).Decode(&body)
			mu.Lock()
			requests[name] = body
			mu.Unlock()
			w.WriteHeader(status)
			_, _ = w.Write([]byte(reply))
		}
	}
	mux.HandleFunc("/deca/v1/threads/t1/prompt", record("prompt", `{"ok":true,"queued":true,"queue_position":2,"prompt_id":"p2","reason":"active_run","queued_prompts":[{"id":"p2","text":"next"}],"event":{"kind":"action","payload":{"action":"prompt","actor":{"user_id":"u@example.com","key":"k1"}}}}`, http.StatusAccepted))
	mux.HandleFunc("/deca/v1/runs/r1/answer", record("answer", `{"ok":true,"event":{"kind":"action","payload":{"action":"answer","actor":{"user_id":"u@example.com"}}}}`, http.StatusOK))
	mux.HandleFunc("/deca/v1/threads/t1/answer", record("thread_answer", `{"ok":true}`, http.StatusOK))
	mux.HandleFunc("/deca/v1/threads/t1/cancel", record("cancel", `{"ok":true,"delivered":false,"run_id":"r1","state":"stopping","event":{"kind":"action","payload":{"action":"cancel","actor":{"user_id":"u@example.com"}}}}`, http.StatusOK))
	srv := httptest.NewServer(mux)
	defer srv.Close()
	c := NewClient(srv.URL, "test-key", "")

	res, err := c.HubPrompt(context.Background(), "t1", "next")
	require.NoError(t, err)
	require.True(t, res.Queued)
	require.Equal(t, 2, res.QueuePosition)
	require.Equal(t, "next", requests["prompt"]["prompt"])
	require.Equal(t, "prompt", res.Event.Payload["action"])

	perm := &HubQuestion{ID: "q1", Method: "session/request_permission", Options: []HubQuestionOption{
		{ID: "allow_once", Label: "Allow once", Kind: "allow_once"},
		{ID: "reject_once", Label: "Reject", Kind: "reject_once"},
	}}
	body := perm.AnswerPayload("reject_once", "", "select")
	require.Equal(t, "reject_once", body["option_id"])
	require.Equal(t, "decline", body["action"])
	require.Equal(t, "q1", body["question_id"])
	body = perm.AnswerPayload("allow_once", "", "select")
	require.Equal(t, "accept", body["action"])

	res, err = c.HubAnswer(context.Background(), "t1", "r1", perm.AnswerPayload("allow_once", "", "select"))
	require.NoError(t, err)
	require.Equal(t, "allow_once", requests["answer"]["option_id"])
	require.Equal(t, "q1", requests["answer"]["question_id"])

	// With no run id the thread route is used.
	_, err = c.HubAnswer(context.Background(), "t1", "", map[string]any{"question_id": "q1", "answer": "yes", "action": "accept"})
	require.NoError(t, err)
	require.Equal(t, "yes", requests["thread_answer"]["answer"])

	res, err = c.HubCancel(context.Background(), "t1")
	require.NoError(t, err)
	require.True(t, res.OK)
	require.False(t, res.Delivered)
	require.Equal(t, "cancel", res.Event.Payload["action"])
}

func TestHubStreamReconnectsWithCursor(t *testing.T) {
	t.Parallel()
	var mu sync.Mutex
	var seen []string
	mux := http.NewServeMux()
	mux.HandleFunc("/deca/v1/threads/t1/stream", func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		seen = append(seen, fmt.Sprintf("cursor=%s last=%s", r.URL.Query().Get("cursor"), r.Header.Get("Last-Event-ID")))
		n := len(seen)
		mu.Unlock()
		w.Header().Set("Content-Type", "text/event-stream")
		flusher, _ := w.(http.Flusher)
		if n == 1 {
			_, _ = w.Write([]byte("id: 5\nevent: state\ndata: {\"thread_id\":\"t1\",\"state\":\"running\"}\n\n"))
		} else {
			_, _ = w.Write([]byte("id: 6\nevent: end\ndata: {\"thread_id\":\"t1\",\"state\":\"done\"}\n\n"))
		}
		if flusher != nil {
			flusher.Flush()
		}
	})
	srv := httptest.NewServer(mux)
	defer srv.Close()
	c := NewClient(srv.URL, "test-key", "")
	stream := c.NewHubStream("t1", "")
	defer stream.Close()

	ev, err := stream.Next(context.Background())
	require.NoError(t, err)
	require.Equal(t, "5", ev.ID)
	require.Equal(t, "state", ev.Event)
	require.Equal(t, "5", stream.Cursor())

	ev, err = stream.Next(context.Background())
	require.NoError(t, err)
	require.Equal(t, "6", ev.ID)
	require.Equal(t, "end", ev.Event)
	require.Equal(t, "6", stream.Cursor())

	mu.Lock()
	defer mu.Unlock()
	require.Len(t, seen, 2)
	require.Equal(t, "cursor= last=", seen[0])
	require.Equal(t, "cursor=5 last=5", seen[1], "a reconnect must replay after the last id")
}

func TestHubReadRetries503AndPromptFailsPlain(t *testing.T) {
	withFastRetries(t)
	retryMaxDelay = 2 * time.Second
	var stateAttempts, promptAttempts atomic.Int32
	mux := http.NewServeMux()
	mux.HandleFunc("/deca/v1/threads/t1/state", func(w http.ResponseWriter, r *http.Request) {
		if stateAttempts.Add(1) == 1 {
			w.Header().Set("Retry-After", "1")
			w.Header().Set("Content-Type", "application/json")
			w.WriteHeader(http.StatusServiceUnavailable)
			_, _ = w.Write([]byte(`{"error":"Could not read the thread state","code":"database_busy","retryable":true,"hint":"Retry the request in a moment."}`))
			return
		}
		_, _ = w.Write([]byte(`{"thread_id":"t1","state":"running"}`))
	})
	mux.HandleFunc("/deca/v1/threads/t1/prompt", func(w http.ResponseWriter, r *http.Request) {
		promptAttempts.Add(1)
		w.Header().Set("Retry-After", "1")
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusServiceUnavailable)
		_, _ = w.Write([]byte(`{"error":"Could not read the thread","code":"database_busy","retryable":true,"hint":"Retry the request in a moment."}`))
	})
	srv := httptest.NewServer(mux)
	defer srv.Close()
	c := NewClient(srv.URL, "test-key", "")

	start := time.Now()
	state, err := c.HubThreadState(context.Background(), "t1")
	require.NoError(t, err)
	require.Equal(t, "running", state.State)
	require.EqualValues(t, 2, stateAttempts.Load())
	require.Greater(t, time.Since(start), 900*time.Millisecond, "the read must honor Retry-After")

	_, err = c.HubPrompt(context.Background(), "t1", "hello")
	require.Error(t, err)
	require.EqualValues(t, 1, promptAttempts.Load(), "a prompt write must not be sent twice")
	require.ErrorContains(t, err, "The API is busy right now (HTTP 503)")
	require.ErrorContains(t, err, "Could not read the thread")
	require.ErrorContains(t, err, "Please try again in a moment.")
}

func TestParseHubQuestionShapes(t *testing.T) {
	t.Parallel()
	require.Nil(t, ParseHubQuestion(json.RawMessage("null")))

	perm := ParseHubQuestion(json.RawMessage(`{"id":1,"method":"session/request_permission","params":{"sessionId":"s","toolCall":{"title":"Run echo"},"options":[{"optionId":"allow_once","name":"Allow once","kind":"allow_once"},{"optionId":"reject_once","name":"Reject once","kind":"reject_once"}]}}`))
	require.NotNil(t, perm)
	require.Equal(t, "session/request_permission", perm.Method)
	require.Equal(t, "Run echo", perm.Prompt)
	require.Len(t, perm.Options, 2)
	require.Equal(t, "allow_once", perm.Options[0].ID)
	require.Equal(t, "Allow once", perm.Options[0].Label)

	elicit := ParseHubQuestion(json.RawMessage(`{"question_id":"q9","method":"elicitation/create","params":{"message":"Pick a color","requestedSchema":{"type":"object","properties":{"color":{"type":"string","enum":["red","blue"]}}}}}`))
	require.NotNil(t, elicit)
	require.Equal(t, "q9", elicit.ID)
	require.Equal(t, "elicitation/create", elicit.Method)
	require.Equal(t, "Pick a color", elicit.Prompt)
	require.NotEmpty(t, elicit.Options)

	wrapped := ParseHubQuestion(json.RawMessage(`{"question":{"question_id":"q2","method":"session/request_permission","prompt":"Allow write?","options":[{"optionId":"yes","name":"Yes"}]}}`))
	require.NotNil(t, wrapped)
	require.Equal(t, "q2", wrapped.ID)
	require.Equal(t, "Allow write?", wrapped.Prompt)
	require.True(t, strings.EqualFold(wrapped.Options[0].Label, "Yes"))
}

// A local run carries its device id and local flag in the hub state, so the
// chat view can show control as read-only on every other device.
func TestHubStateLocalRunFields(t *testing.T) {
	t.Parallel()
	mux := http.NewServeMux()
	mux.HandleFunc("/deca/v1/threads/t-local/state", func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte(`{"thread_id":"t-local","run_id":"r-local","state":"running","run_state":"running","live":true,"run":{"id":"r-local","thread_id":"t-local","state":"running","local":true,"device_id":"laptop-device-1"}}`))
	})
	srv := httptest.NewServer(mux)
	defer srv.Close()
	c := NewClient(srv.URL, "test-key", "")

	state, err := c.HubThreadState(context.Background(), "t-local")
	require.NoError(t, err)
	require.NotNil(t, state.Run)
	require.True(t, state.Run.Local)
	require.Equal(t, "laptop-device-1", state.Run.DeviceID)
}

// A hub read retries one transient 500, so a single bad API instance does
// not fail opening a thread or reading its state.
func TestHubReadRetriesTransient500(t *testing.T) {
	t.Parallel()
	var calls int32
	mux := http.NewServeMux()
	mux.HandleFunc("/deca/v1/threads/t-flaky/state", func(w http.ResponseWriter, r *http.Request) {
		calls++
		if calls == 1 {
			w.WriteHeader(http.StatusInternalServerError)
			_, _ = w.Write([]byte(`{"error":"Could not read the thread state"}`))
			return
		}
		_, _ = w.Write([]byte(`{"thread_id":"t-flaky","state":"running","live":true}`))
	})
	srv := httptest.NewServer(mux)
	defer srv.Close()
	c := NewClient(srv.URL, "test-key", "")

	state, err := c.HubThreadState(context.Background(), "t-flaky")
	require.NoError(t, err)
	require.Equal(t, "t-flaky", state.ThreadID)
	require.Equal(t, int32(2), calls)
}
