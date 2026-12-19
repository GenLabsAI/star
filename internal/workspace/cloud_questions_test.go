package workspace

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"sync"
	"testing"
	"time"

	"github.com/charmbracelet/crush/internal/app"
	"github.com/charmbracelet/crush/internal/cloud"
	"github.com/charmbracelet/crush/internal/question"
	"github.com/stretchr/testify/require"
)

// fakeHub is a small stand-in for the account thread question routes. It
// keeps the pending question in its own state, the way the real route
// rebuilds it from the thread's saved events.
type fakeHub struct {
	mu        sync.Mutex
	pending   map[string]any
	last      map[string]any
	state     string
	runID     string
	answers   []map[string]any
	cancels   int
	wrongUser bool
}

func (h *fakeHub) setPending(q map[string]any, state string) {
	h.mu.Lock()
	defer h.mu.Unlock()
	h.pending = q
	h.state = state
}

func (h *fakeHub) setState(state string) {
	h.mu.Lock()
	defer h.mu.Unlock()
	h.state = state
}

func (h *fakeHub) answerCalls() []map[string]any {
	h.mu.Lock()
	defer h.mu.Unlock()
	return append([]map[string]any(nil), h.answers...)
}

func liveAskQuestion(id, text string) map[string]any {
	return map[string]any{
		"id":              id,
		"method":          "ask",
		"jsonrpc_id":      "deca-ask-" + id,
		"input_kind":      "choice",
		"text":            text,
		"allow_free_text": false,
		"thread_id":       "t1",
		"run_id":          "r1",
		"session_id":      "cloud-session",
		"answered":        false,
		"options": []map[string]any{
			{"id": "yes", "label": "yes", "kind": "", "description": ""},
			{"id": "no", "label": "no", "kind": "", "description": ""},
		},
	}
}

func (h *fakeHub) handler() http.Handler {
	mux := http.NewServeMux()
	questionReply := func(w http.ResponseWriter) {
		h.mu.Lock()
		defer h.mu.Unlock()
		reply := map[string]any{
			"thread_id":        "t1",
			"run_id":           h.runID,
			"state":            h.state,
			"answered":         h.pending == nil,
			"pending_question": h.pending,
		}
		if h.pending != nil {
			reply["question"] = h.pending
		} else if h.last != nil {
			reply["question"] = h.last
		} else {
			reply["question"] = nil
		}
		_ = json.NewEncoder(w).Encode(reply)
	}
	stateReply := func(w http.ResponseWriter) {
		h.mu.Lock()
		defer h.mu.Unlock()
		_ = json.NewEncoder(w).Encode(map[string]any{
			"thread_id":        "t1",
			"run_id":           h.runID,
			"state":            h.state,
			"run_state":        h.state,
			"live":             true,
			"attached":         true,
			"pending_question": h.pending,
		})
	}
	checkAuth := func(w http.ResponseWriter, r *http.Request) bool {
		if r.Header.Get("Authorization") != "Bearer good-key" {
			w.WriteHeader(http.StatusForbidden)
			_, _ = w.Write([]byte(`{"error":"not your thread"}`))
			return false
		}
		return true
	}
	answer := func(w http.ResponseWriter, r *http.Request) {
		if !checkAuth(w, r) {
			return
		}
		var body map[string]any
		_ = json.NewDecoder(r.Body).Decode(&body)
		h.mu.Lock()
		defer h.mu.Unlock()
		if h.pending == nil {
			w.WriteHeader(http.StatusConflict)
			_, _ = w.Write([]byte(`{"ok":false,"reason":"no_pending_question"}`))
			return
		}
		if fmt.Sprint(body["question_id"]) != fmt.Sprint(h.pending["id"]) {
			w.WriteHeader(http.StatusConflict)
			_, _ = w.Write([]byte(`{"ok":false,"reason":"question_mismatch"}`))
			return
		}
		h.answers = append(h.answers, body)
		last := make(map[string]any, len(h.pending)+3)
		for k, v := range h.pending {
			last[k] = v
		}
		last["answered"] = true
		last["option_id"] = body["option_id"]
		last["answer"] = body["answer"]
		h.last = last
		h.pending = nil
		if body["action"] == "cancel" {
			h.state = "running"
		}
		_ = json.NewEncoder(w).Encode(map[string]any{
			"ok":               true,
			"pending_question": nil,
			"question":         last,
		})
	}
	mux.HandleFunc("/deca/v1/threads/t1/question", func(w http.ResponseWriter, r *http.Request) {
		if !checkAuth(w, r) {
			return
		}
		questionReply(w)
	})
	mux.HandleFunc("/deca/v1/threads/t1/state", func(w http.ResponseWriter, r *http.Request) {
		if !checkAuth(w, r) {
			return
		}
		stateReply(w)
	})
	mux.HandleFunc("/deca/v1/threads/t1/answer", answer)
	mux.HandleFunc("/deca/v1/runs/r1/answer", answer)
	mux.HandleFunc("/deca/v1/threads/t1/cancel", func(w http.ResponseWriter, r *http.Request) {
		if !checkAuth(w, r) {
			return
		}
		h.mu.Lock()
		h.cancels++
		h.pending = nil
		h.state = "stopped"
		h.mu.Unlock()
		_, _ = w.Write([]byte(`{"ok":true,"state":"stopped"}`))
	})
	return mux
}

func newCloudQuestionTestWorkspace(t *testing.T, h *fakeHub) (*AppWorkspace, *app.App) {
	t.Helper()
	srv := httptest.NewServer(h.handler())
	t.Cleanup(srv.Close)
	t.Setenv("DECA_AGENT_API_BASE_URL", srv.URL)
	t.Setenv("DECA_API_KEY", "good-key")
	oldInterval := cloudQuestionPollInterval
	cloudQuestionPollInterval = 20 * time.Millisecond
	t.Cleanup(func() { cloudQuestionPollInterval = oldInterval })
	a := app.NewForTest(t.Context())
	t.Cleanup(a.ShutdownForTest)
	return &AppWorkspace{app: a}, a
}

func pendingQuestion(t *testing.T, a *app.App, batchID string) question.Request {
	t.Helper()
	for _, req := range a.Questions.Pending() {
		if req.ID == batchID {
			return req
		}
	}
	return question.Request{}
}

func TestCloudQuestionAskAndAnswer(t *testing.T) {
	h := &fakeHub{runID: "r1", state: "waiting", pending: liveAskQuestion("q-1", "Approve hub chat proof?")}
	w, a := newCloudQuestionTestWorkspace(t, h)

	watch := w.startCloudQuestionWatch("s1", "t1", "r1")
	require.NotNil(t, watch)
	batchID := "cloud:t1:q-1"
	require.Eventually(t, func() bool {
		return pendingQuestion(t, a, batchID).ID == batchID
	}, 2*time.Second, 10*time.Millisecond)

	req := pendingQuestion(t, a, batchID)
	require.Equal(t, "s1", req.SessionID)
	require.Len(t, req.Questions, 1)
	require.Equal(t, question.TypeSingleChoice, req.Questions[0].Type)
	require.Equal(t, "Approve hub chat proof?", req.Questions[0].Text)
	require.Len(t, req.Questions[0].Choices, 2)
	require.Equal(t, "yes", req.Questions[0].Choices[0].ID)

	// A different account is refused by the answer route.
	bad := cloud.NewClient(cloud.APIBaseURL(), "other-key", "")
	_, err := bad.HubAnswer(context.Background(), "t1", "r1", map[string]any{"question_id": "q-1", "option_id": "yes", "action": "select"})
	require.Error(t, err)
	require.ErrorContains(t, err, "HTTP 403")
	require.Empty(t, h.answerCalls())

	// The owner answers through the same form a local question uses.
	require.True(t, a.Questions.Answer(batchID, []question.Answer{{
		QuestionID:  "q-1",
		SelectedIDs: []string{"yes"},
	}}))
	require.Eventually(t, func() bool {
		return len(h.answerCalls()) == 1
	}, 2*time.Second, 10*time.Millisecond)
	call := h.answerCalls()[0]
	require.Equal(t, "q-1", call["question_id"])
	require.Equal(t, "yes", call["option_id"])
	require.Equal(t, "yes", call["answer"])
	require.Equal(t, "select", call["action"])

	require.Eventually(t, func() bool {
		return len(a.Questions.Pending()) == 0
	}, 2*time.Second, 10*time.Millisecond)

	// The answer reaches the waiting run and the run continues.
	h.setState("running")
	require.Eventually(t, func() bool {
		h.mu.Lock()
		defer h.mu.Unlock()
		return h.state == "running" && h.pending == nil
	}, 2*time.Second, 10*time.Millisecond)

	// When the run stops, the watcher stops and any form clears.
	h.setPending(liveAskQuestion("q-1b", "Still there?"), "waiting")
	require.Eventually(t, func() bool {
		return pendingQuestion(t, a, "cloud:t1:q-1b").ID != ""
	}, 2*time.Second, 10*time.Millisecond)
	h.setState("stopped")
	require.Eventually(t, func() bool {
		return len(a.Questions.Pending()) == 0
	}, 2*time.Second, 10*time.Millisecond)
	require.Eventually(t, func() bool {
		w.cloudQuestionMu.Lock()
		defer w.cloudQuestionMu.Unlock()
		return w.cloudQuestions["s1"] == nil
	}, 2*time.Second, 10*time.Millisecond)
	require.Len(t, h.answerCalls(), 1, "a stopped run must not post another answer")
}

func TestCloudQuestionPendingSurvivesReload(t *testing.T) {
	h := &fakeHub{runID: "r1", state: "waiting", pending: liveAskQuestion("q-reload", "Answer after reload?")}

	// First open shows the pending question.
	w1, a1 := newCloudQuestionTestWorkspace(t, h)
	w1.startCloudQuestionWatch("s1", "t1", "r1")
	batchID := "cloud:t1:q-reload"
	require.Eventually(t, func() bool {
		return pendingQuestion(t, a1, batchID).ID == batchID
	}, 2*time.Second, 10*time.Millisecond)
	w1.stopCloudQuestionWatch("s1", nil)
	require.Eventually(t, func() bool {
		return len(a1.Questions.Pending()) == 0
	}, 2*time.Second, 10*time.Millisecond)

	// A fresh app (a reload) reads the same thread and sees it again.
	w2, a2 := newCloudQuestionTestWorkspace(t, h)
	w2.startCloudQuestionWatch("s1", "t1", "")
	require.Eventually(t, func() bool {
		return pendingQuestion(t, a2, batchID).ID == batchID
	}, 2*time.Second, 10*time.Millisecond)
	require.True(t, a2.Questions.Answer(batchID, []question.Answer{{
		QuestionID:  "q-reload",
		SelectedIDs: []string{"no"},
	}}))
	require.Eventually(t, func() bool {
		calls := h.answerCalls()
		return len(calls) == 1 && calls[0]["option_id"] == "no"
	}, 2*time.Second, 10*time.Millisecond)
}

func TestCloudQuestionCancelClearsPending(t *testing.T) {
	h := &fakeHub{runID: "r1", state: "waiting", pending: liveAskQuestion("q-cancel", "Cancel this?")}
	w, a := newCloudQuestionTestWorkspace(t, h)
	w.startCloudQuestionWatch("s1", "t1", "r1")
	batchID := "cloud:t1:q-cancel"
	require.Eventually(t, func() bool {
		return pendingQuestion(t, a, batchID).ID == batchID
	}, 2*time.Second, 10*time.Millisecond)

	// Dismissing the form declines the pending question through the
	// answer route so the form clears and the run can continue.
	require.True(t, a.Questions.Cancel(batchID))
	require.Eventually(t, func() bool {
		calls := h.answerCalls()
		return len(calls) == 1 && calls[0]["action"] == "cancel" && calls[0]["question_id"] == "q-cancel"
	}, 2*time.Second, 10*time.Millisecond)
	require.Eventually(t, func() bool {
		return len(a.Questions.Pending()) == 0
	}, 2*time.Second, 10*time.Millisecond)
}

func TestCloudQuestionExternalClearCancelsForm(t *testing.T) {
	h := &fakeHub{runID: "r1", state: "waiting", pending: liveAskQuestion("q-gone", "Answered elsewhere?")}
	w, a := newCloudQuestionTestWorkspace(t, h)
	w.startCloudQuestionWatch("s1", "t1", "r1")
	batchID := "cloud:t1:q-gone"
	require.Eventually(t, func() bool {
		return pendingQuestion(t, a, batchID).ID == batchID
	}, 2*time.Second, 10*time.Millisecond)

	// Another client (for example a browser) answers; the local form
	// closes and no second answer is posted.
	h.setPending(nil, "running")
	require.Eventually(t, func() bool {
		return len(a.Questions.Pending()) == 0
	}, 2*time.Second, 10*time.Millisecond)
	time.Sleep(60 * time.Millisecond)
	require.Empty(t, h.answerCalls())
}

func TestCloudQuestionAgentCancelClearsPending(t *testing.T) {
	h := &fakeHub{runID: "r1", state: "waiting", pending: liveAskQuestion("q-stop", "Stop this run?")}
	w, a := newCloudQuestionTestWorkspace(t, h)
	w.startCloudQuestionWatch("s1", "t1", "r1")
	batchID := "cloud:t1:q-stop"
	require.Eventually(t, func() bool {
		return pendingQuestion(t, a, batchID).ID == batchID
	}, 2*time.Second, 10*time.Millisecond)

	w.cloudMu.Lock()
	w.cloudRuns = map[string]context.CancelFunc{"s1": func() {}}
	w.cloudMu.Unlock()
	w.AgentCancel("s1")

	require.Eventually(t, func() bool {
		return len(a.Questions.Pending()) == 0
	}, 2*time.Second, 10*time.Millisecond)
	require.Eventually(t, func() bool {
		h.mu.Lock()
		defer h.mu.Unlock()
		return h.cancels == 1 && h.pending == nil
	}, 2*time.Second, 10*time.Millisecond)
	require.Empty(t, h.answerCalls(), "stopping the run must not post an answer")
}
