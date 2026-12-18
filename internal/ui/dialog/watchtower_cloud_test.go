package dialog

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"sync"
	"testing"
	"time"

	tea "charm.land/bubbletea/v2"
	"github.com/charmbracelet/crush/internal/cloud"
	"github.com/charmbracelet/crush/internal/question"
	"github.com/charmbracelet/crush/internal/ui/common"
	"github.com/charmbracelet/crush/internal/ui/styles"
	"github.com/charmbracelet/crush/internal/watchtower"
	"github.com/stretchr/testify/require"
)

func cloudQuestionRow(now time.Time) watchtower.Session {
	q := &cloud.HubQuestion{
		ID:     "q1",
		Method: "session/request_permission",
		Prompt: "Run echo LIVE-PROOF?",
		Options: []cloud.HubQuestionOption{
			{ID: "allow_once", Label: "Allow once", Kind: "allow_once"},
			{ID: "reject_once", Label: "Reject", Kind: "reject_once"},
		},
	}
	row := watchtower.Session{
		ID:           "cloud-live",
		ThreadID:     "thread-live",
		Title:        "Live cloud agent",
		Source:       "cloud",
		Machine:      "deca cloud",
		Model:        "deca-2.6-mini",
		State:        watchtower.StateWaiting,
		RunID:        "run-live",
		Live:         true,
		Attached:     true,
		StartedAt:    now.Add(-time.Minute),
		LastActivity: now,
		HubQuestion:  q,
		Question:     watchtower.QuestionFromHub(q, "thread-live", "run-live"),
		Recent: []watchtower.Event{
			{At: now.Add(-30 * time.Second), Role: "assistant", Text: "Need approval to run the command."},
		},
	}
	return row
}

func cloudRunningRow(now time.Time) watchtower.Session {
	return watchtower.Session{
		ID:           "cloud-run",
		ThreadID:     "thread-run",
		Title:        "Running cloud agent",
		Source:       "cloud",
		Machine:      "deca cloud",
		Model:        "deca-2.6-mini",
		State:        watchtower.StateRunning,
		RunID:        "run-active",
		Live:         true,
		Attached:     true,
		StartedAt:    now.Add(-20 * time.Second),
		LastActivity: now,
		Recent:       []watchtower.Event{{At: now.Add(-10 * time.Second), Role: "assistant", Text: "Working."}},
	}
}

func newCloudWatchtower(t *testing.T, handler http.HandlerFunc) (*Watchtower, *httptest.Server) {
	t.Helper()
	srv := httptest.NewServer(handler)
	t.Cleanup(srv.Close)
	s := styles.CharmtonePantera()
	com := &common.Common{Styles: &s}
	svc := watchtower.New(nil, nil, "here", "", "")
	svc.SetHubClient(cloud.NewClient(srv.URL, "test-key", ""))
	return newWatchtower(com, svc), srv
}

func TestWatchtowerCloudWaitingCardAnswersThroughHub(t *testing.T) {
	t.Parallel()
	var mu sync.Mutex
	var path string
	var body map[string]any
	w, _ := newCloudWatchtower(t, func(rw http.ResponseWriter, req *http.Request) {
		mu.Lock()
		path = req.URL.Path
		_ = json.NewDecoder(req.Body).Decode(&body)
		mu.Unlock()
		_, _ = rw.Write([]byte(`{"ok":true,"event":{"kind":"action","payload":{"action":"answer","actor":{"user_id":"owner@example.com"}}}}`))
	})
	w.SetSnapshot(watchtower.Snapshot{SignedIn: true, Machine: "here", At: time.Now(), Sessions: []watchtower.Session{cloudQuestionRow(time.Now())}})
	view := drawWatchtower(w, 140, 45)
	require.Contains(t, view, "enter to answer here")
	require.NotContains(t, view, "can't answer from here")

	// Enter on a cloud waiting card opens the same inline form as a local card.
	w.selectCard(0)
	w.HandleMsg(tea.KeyPressMsg{Code: tea.KeyEnter})
	require.Equal(t, 0, w.expanded)
	require.NotNil(t, w.form)
	formView := drawWatchtower(w, 140, 45)
	require.Contains(t, formView, "Run echo LIVE-PROOF?")
	require.Contains(t, formView, "Allow once")

	// Submit the answer: it posts the ACP option id to the hub answer route.
	w.submitAnswer([]question.Answer{{QuestionID: "q1", SelectedIDs: []string{"allow_once"}}})
	require.NotNil(t, w.queuedCmd, "the hub answer must be queued as a message command")
	msg := w.queuedCmd()
	w.queuedCmd = nil
	action := w.HandleMsg(msg)
	require.IsType(t, ActionCmd{}, action, "a successful answer refreshes the card")
	require.Equal(t, -1, w.expanded, "the form closes only after the hub accepts the answer")
	require.Contains(t, w.notice, "You answered")
	require.Contains(t, w.notice, "Allow once")
	require.Contains(t, w.notice, "owner@example.com")

	mu.Lock()
	defer mu.Unlock()
	require.Equal(t, "/deca/v1/runs/run-live/answer", path)
	require.Equal(t, "q1", body["question_id"])
	require.Equal(t, "allow_once", body["option_id"])
	require.Equal(t, "accept", body["action"])
}

func TestWatchtowerCloudAnswerFailureIsNotFaked(t *testing.T) {
	t.Parallel()
	w, _ := newCloudWatchtower(t, func(rw http.ResponseWriter, req *http.Request) {
		rw.WriteHeader(http.StatusConflict)
		_, _ = rw.Write([]byte(`{"code":"no_pending_question","error":"no pending question","ok":false}`))
	})
	w.SetSnapshot(watchtower.Snapshot{SignedIn: true, Machine: "here", At: time.Now(), Sessions: []watchtower.Session{cloudQuestionRow(time.Now())}})
	w.selectCard(0)
	w.HandleMsg(tea.KeyPressMsg{Code: tea.KeyEnter})
	require.NotNil(t, w.form)

	w.submitAnswer([]question.Answer{{QuestionID: "q1", SelectedIDs: []string{"allow_once"}}})
	msg := w.queuedCmd()
	w.queuedCmd = nil
	w.HandleMsg(msg)
	require.Equal(t, 0, w.expanded, "a failed answer keeps the form open")
	require.Contains(t, w.notice, "Answer failed")
	require.Contains(t, w.notice, "No question is waiting")
	require.NotContains(t, w.notice, "You answered")
}

func TestWatchtowerCloudDetailPromptAndCancel(t *testing.T) {
	t.Parallel()
	var mu sync.Mutex
	var promptBody map[string]any
	cancels := 0
	w, _ := newCloudWatchtower(t, func(rw http.ResponseWriter, req *http.Request) {
		mu.Lock()
		defer mu.Unlock()
		switch req.URL.Path {
		case "/deca/v1/threads/thread-run/prompt":
			_ = json.NewDecoder(req.Body).Decode(&promptBody)
			rw.WriteHeader(http.StatusAccepted)
			_, _ = rw.Write([]byte(`{"ok":true,"queued":true,"queue_position":1,"prompt_id":"p1","reason":"active_run","queued_prompts":[{"id":"p1","text":"also do this"}],"event":{"kind":"action","payload":{"action":"prompt","actor":{"user_id":"owner@example.com"}}}}`))
		case "/deca/v1/threads/thread-run/cancel":
			cancels++
			_, _ = rw.Write([]byte(`{"ok":true,"delivered":false,"run_id":"run-active","state":"stopping","event":{"kind":"action","payload":{"action":"cancel","actor":{"user_id":"owner@example.com"}}}}`))
		default:
			rw.WriteHeader(http.StatusNotFound)
		}
	})
	w.SetSnapshot(watchtower.Snapshot{SignedIn: true, Machine: "here", At: time.Now(), Sessions: []watchtower.Session{cloudRunningRow(time.Now())}})
	drawWatchtower(w, 120, 36)
	w.selectCard(0)
	action := w.HandleMsg(tea.KeyPressMsg{Code: tea.KeyEnter})
	// The detail view starts the hub stream; no hub route exists in this
	// fake for the stream, so either an ActionCmd or nil is fine here.
	require.True(t, w.detail)
	detail := drawWatchtower(w, 120, 36)
	require.Contains(t, detail, "Running cloud agent")
	require.Contains(t, detail, "live view")
	require.Contains(t, detail, "deca-2.6-mini")
	require.Contains(t, detail, "x stop run")
	require.NotContains(t, detail, "read-only")
	_ = action

	// p opens the prompt input; typing and enter sends it to the hub.
	w.HandleMsg(tea.KeyPressMsg{Code: 'p', Text: "p"})
	require.True(t, w.promptOpen)
	for _, r := range "also do this" {
		w.HandleMsg(tea.KeyPressMsg{Code: r, Text: string(r)})
	}
	promptAction := w.HandleMsg(tea.KeyPressMsg{Code: tea.KeyEnter})
	cmdAction, ok := promptAction.(ActionCmd)
	require.True(t, ok, "enter sends the prompt as a command")
	msg := cmdAction.Cmd()
	refreshAction := w.HandleMsg(msg)
	require.IsType(t, ActionCmd{}, refreshAction)
	require.Contains(t, w.notice, "Prompt queued at position 1")
	require.Contains(t, w.notice, "owner@example.com")

	mu.Lock()
	require.Equal(t, "also do this", promptBody["prompt"])
	mu.Unlock()

	// x asks the hub to cancel and says plainly that no runner received it.
	cancelAction := w.HandleMsg(tea.KeyPressMsg{Code: 'x', Text: "x"})
	cmdAction, ok = cancelAction.(ActionCmd)
	require.True(t, ok)
	w.HandleMsg(cmdAction.Cmd())
	require.Contains(t, w.notice, "no live runner received it")
	require.Contains(t, w.notice, "owner@example.com")
	mu.Lock()
	require.Equal(t, 1, cancels)
	mu.Unlock()
}
