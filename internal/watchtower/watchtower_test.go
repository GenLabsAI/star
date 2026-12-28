package watchtower

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"sync"
	"testing"
	"time"

	"github.com/charmbracelet/crush/internal/cloud"
	"github.com/charmbracelet/crush/internal/question"
	"github.com/charmbracelet/crush/internal/session"
	"github.com/charmbracelet/crush/internal/threads"
	"github.com/stretchr/testify/require"
)

type fakeAccount struct {
	mu        sync.Mutex
	threads   []threads.Thread
	runs      []threads.Run
	events    map[string][]threads.Event
	err       error
	unread    threads.Unread
	unreadErr error
	marked    map[string]string
	markedDev string
}

func (f *fakeAccount) ListThreads(context.Context, string, string) ([]threads.Thread, error) {
	return f.threads, f.err
}

func (f *fakeAccount) ListRuns(context.Context, string, string) ([]threads.Run, error) {
	return f.runs, f.err
}

func (f *fakeAccount) GetThread(_ context.Context, id string, _ int) (threads.Snapshot, error) {
	if f.err != nil {
		return threads.Snapshot{}, f.err
	}
	return threads.Snapshot{Events: f.events[id]}, nil
}

func (f *fakeAccount) UnreadThreads(_ context.Context, deviceID string) (threads.Unread, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.unreadErr != nil {
		return threads.Unread{}, f.unreadErr
	}
	f.markedDev = deviceID
	return f.unread, nil
}

func (f *fakeAccount) MarkThreadSeen(_ context.Context, deviceID, threadID, seenAt string) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.marked == nil {
		f.marked = map[string]string{}
	}
	f.marked[threadID] = seenAt
	f.markedDev = deviceID
	return nil
}

type fakeLocal struct {
	sessions []session.Session
	busy     map[string]bool
	err      error
}

func (f *fakeLocal) ListSessions(context.Context) ([]session.Session, error) {
	return f.sessions, f.err
}

func (f *fakeLocal) Busy(id string) bool { return f.busy[id] }

func messageEvent(seq int64, role, text string) threads.Event {
	payload, _ := json.Marshal(map[string]any{
		"role": role,
		"parts": []map[string]any{
			{"type": "text", "text": text},
		},
	})
	return threads.Event{Sequence: seq, Kind: threads.EventKindMessage, Payload: payload}
}

func helperEvent(seq int64, id, name, state string) threads.Event {
	payload, _ := json.Marshal(map[string]any{
		"helper_id": id,
		"name":      name,
		"state":     state,
	})
	return threads.Event{Sequence: seq, Kind: threads.EventKindHelper, Payload: payload}
}

func cursorFile(t *testing.T, dir, sessionID, threadID string) {
	t.Helper()
	require.NoError(t, os.MkdirAll(dir, 0o755))
	data, err := json.Marshal(map[string]any{"thread_id": threadID})
	require.NoError(t, err)
	require.NoError(t, os.WriteFile(filepath.Join(dir, sessionID+".json"), data, 0o644))
}

// waitForEvents waits until the background transcript reads have landed.
func waitForEvents(t *testing.T, svc *Service) {
	t.Helper()
	require.Eventually(t, func() bool {
		svc.eventsMu.Lock()
		defer svc.eventsMu.Unlock()
		return len(svc.events) >= 2
	}, 2*time.Second, 10*time.Millisecond)
}

func TestRefreshMergesThisMachineAndTheCloud(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	cursorFile(t, dir, "sess-local", "thread-local")

	account := &fakeAccount{
		threads: []threads.Thread{
			{ID: "thread-local", Title: "Fix checkout retry", Source: "local", ProjectKey: "github.com/genlabsai/star",
				LastEventAt: "2026-12-11T22:00:05Z", State: "active"},
			{ID: "thread-cloud", Title: "Cloud release check", Source: "cloud",
				LastEventAt: "2026-12-11T21:59:00Z", State: "active"},
		},
		runs: []threads.Run{
			{ID: "run-local", ThreadID: "thread-local", Machine: "here", Model: "deca-2.6-mini",
				State: "running", StartedAt: "2026-12-11T22:00:00Z"},
			{ID: "run-cloud", ThreadID: "thread-cloud", Machine: "2a9e7br45r", Model: "deca-2.5-mini",
				State: "done", StartedAt: "2026-12-11T21:58:00Z", EndedAt: "2026-12-11T21:59:00Z"},
		},
		events: map[string][]threads.Event{
			"thread-local": {
				messageEvent(1, "user", "Fix the failing checkout retry test."),
				helperEvent(2, "helper-1", "auth-review", "running"),
				helperEvent(3, "helper-1", "auth-review", "done"),
			},
			"thread-cloud": {
				messageEvent(1, "user", "Reply with the single word CLOUD."),
				messageEvent(2, "assistant", "CLOUD"),
			},
		},
	}
	local := &fakeLocal{
		sessions: []session.Session{{ID: "sess-local", Title: "Fix checkout retry"}},
	}

	svc := New(account, local, "here", dir, filepath.Join(dir, "seen.json"))
	snap := svc.Refresh(context.Background())
	waitForEvents(t, svc)
	snap = svc.Refresh(context.Background())
	require.True(t, snap.SignedIn)
	require.Empty(t, snap.AccountErr)
	require.Len(t, snap.Sessions, 2)

	byTitle := map[string]Session{}
	for _, row := range snap.Sessions {
		byTitle[row.Title] = row
	}
	localRow := byTitle["Fix checkout retry"]
	require.Equal(t, "sess-local", localRow.LocalSessionID)
	require.True(t, localRow.OnThisMachine())
	require.Equal(t, StateRunning, localRow.State)
	require.Equal(t, "Fix the failing checkout retry test.", localRow.Prompt)
	require.Len(t, localRow.Helpers, 1)
	require.Equal(t, "auth-review", localRow.Helpers[0].Name)
	require.Equal(t, StateDone, localRow.Helpers[0].State, "the newest helper state wins")

	cloudRow := byTitle["Cloud release check"]
	require.Empty(t, cloudRow.LocalSessionID)
	require.False(t, cloudRow.OnThisMachine())
	require.Equal(t, "cloud", cloudRow.Source)
	require.Equal(t, StateDone, cloudRow.State)
	require.True(t, cloudRow.Seen, "the first look saves old sessions as seen")
	require.Equal(t, "CLOUD", cloudRow.Recent[0].Text)
	require.Equal(t, StateRunning, snap.Sessions[0].State, "a running session sorts before a finished one")
}

func TestRefreshSignedOutShowsThisMachineOnly(t *testing.T) {
	t.Parallel()
	local := &fakeLocal{
		sessions: []session.Session{
			{ID: "sess-a", Title: "Working session", UpdatedAt: time.Now().Unix()},
			{ID: "sess-child", Title: "helper work", ParentSessionID: "sess-a", UpdatedAt: time.Now().Unix()},
			{ID: "title-sess-a", Title: "title-abc"},
		},
		busy: map[string]bool{"sess-a": true},
	}
	svc := New(nil, local, "here", "", "")
	snap := svc.Refresh(context.Background())
	require.False(t, snap.SignedIn)
	require.Len(t, snap.Sessions, 1)
	row := snap.Sessions[0]
	require.Equal(t, "sess-a", row.LocalSessionID)
	require.Equal(t, StateRunning, row.State)
	require.Len(t, row.Helpers, 1)
	require.Equal(t, "helper work", row.Helpers[0].Name)
	require.Equal(t, StateDone, row.Helpers[0].State)
}

func TestRefreshAccountFailureKeepsLocalSessions(t *testing.T) {
	t.Parallel()
	account := &fakeAccount{err: errors.New("HTTP 503")}
	local := &fakeLocal{sessions: []session.Session{{ID: "sess-a", Title: "Local only"}}}
	svc := New(account, local, "here", "", "")
	snap := svc.Refresh(context.Background())
	require.Equal(t, "HTTP 503", snap.AccountErr)
	require.Len(t, snap.Sessions, 1)
	require.Equal(t, "Local only", snap.Sessions[0].Title)
}

func TestRefreshMarksLocalSessionWaitingWithPendingQuestion(t *testing.T) {
	t.Parallel()
	local := &fakeLocal{
		sessions: []session.Session{{ID: "sess-a", Title: "Asking session"}},
	}
	svc := New(nil, local, "here", "", "")
	svc.SetPendingProvider(func() []question.Request {
		return []question.Request{{
			ID:        "batch-1",
			SessionID: "sess-a",
			Questions: []question.Question{{ID: "q1", Type: question.TypeFreeText, Text: "Which branch?"}},
		}}
	})
	snap := svc.Refresh(context.Background())
	require.Len(t, snap.Sessions, 1)
	row := snap.Sessions[0]
	require.Equal(t, StateWaiting, row.State, "a pending question makes the local card waiting")
	require.NotNil(t, row.Question)
	require.Equal(t, "batch-1", row.Question.ID)
	require.Equal(t, "Which branch?", row.Question.Questions[0].Text)
}

func TestStateNormalization(t *testing.T) {
	t.Parallel()
	cases := map[string]State{
		"active":   StateStarting,
		"created":  StateStarting,
		"running":  StateRunning,
		"waiting":  StateWaiting,
		"done":     StateDone,
		"failed":   StateFailed,
		"stopped":  StateStopped,
		"whatever": StateDone,
	}
	for in, want := range cases {
		require.Equal(t, want, normalizeState(in), in)
	}
}

func TestRefreshKeepsLastGoodListWhenTheAccountDrops(t *testing.T) {
	t.Parallel()
	account := &fakeAccount{
		threads: []threads.Thread{{ID: "thread-a", Title: "Kept session", Source: "cloud"}},
		runs:    []threads.Run{{ID: "run-a", ThreadID: "thread-a", State: "done", Machine: "deca cloud"}},
	}
	svc := New(account, &fakeLocal{}, "here", "", "")
	first := svc.Refresh(context.Background())
	require.Len(t, first.Sessions, 1)

	account.err = errors.New("HTTP 503")
	second := svc.Refresh(context.Background())
	require.Equal(t, "HTTP 503", second.AccountErr)
	require.Len(t, second.Sessions, 1)
	require.Equal(t, "Kept session", second.Sessions[0].Title)
}

func TestUnreadComesFromTheAccountAndMarkSeenRecordsIt(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	seenPath := filepath.Join(dir, "watchtower-seen.json")
	account := &fakeAccount{
		threads: []threads.Thread{{ID: "thread-a", Title: "Finished work", Source: "cloud"}},
		runs: []threads.Run{
			{ID: "run-1", ThreadID: "thread-a", State: "done", Machine: "deca cloud",
				StartedAt: "2026-12-11T21:58:00Z", EndedAt: "2026-12-11T21:59:00Z"},
		},
		unread: threads.Unread{
			Count:   1,
			Threads: []threads.UnreadThread{{ThreadID: "thread-a"}},
		},
	}
	svc := New(account, &fakeLocal{}, "here", dir, seenPath)
	snap := svc.Refresh(context.Background())
	require.Len(t, snap.Sessions, 1)
	require.False(t, snap.Sessions[0].Seen, "an account-unread thread shows the badge")
	require.Equal(t, 1, snap.UnreadCount)
	require.NotEmpty(t, account.markedDev, "the unread read carries this machine's device id")

	// Opening it records the seen point on the account for this device.
	svc.MarkSeen(snap.Sessions[0])
	require.Eventually(t, func() bool {
		account.mu.Lock()
		defer account.mu.Unlock()
		return account.marked["thread-a"] != ""
	}, 2*time.Second, 10*time.Millisecond)

	// The account now reports no unread threads.
	account.mu.Lock()
	account.unread = threads.Unread{}
	account.mu.Unlock()
	snap = svc.Refresh(context.Background())
	require.Len(t, snap.Sessions, 1)
	require.True(t, snap.Sessions[0].Seen)
	require.Equal(t, 0, snap.UnreadCount)
}

func TestUnreadRouteMissingLeavesNoBadges(t *testing.T) {
	t.Parallel()
	account := &fakeAccount{
		threads:   []threads.Thread{{ID: "thread-a", Title: "Finished work", Source: "cloud"}},
		runs:      []threads.Run{{ID: "run-1", ThreadID: "thread-a", State: "done", Machine: "deca cloud"}},
		unreadErr: &threads.RouteMissingError{Method: http.MethodGet, Path: "/deca/v1/threads/unread", Status: http.StatusNotFound},
	}
	svc := New(account, &fakeLocal{}, "here", t.TempDir(), "")
	snap := svc.Refresh(context.Background())
	require.Len(t, snap.Sessions, 1)
	require.True(t, snap.Sessions[0].Seen, "no unread route means no untrusted badge")
	require.Equal(t, 0, snap.UnreadCount)
}

func TestFirstLookWaitsForTheAccountRead(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	seenPath := filepath.Join(dir, "watchtower-seen.json")
	account := &fakeAccount{err: errors.New("HTTP 503")}
	svc := New(account, &fakeLocal{}, "here", "", seenPath)
	_ = svc.Refresh(context.Background())

	// The account read works later. The sessions it returns already existed
	// before the first successful look, so they are not unread.
	account.err = nil
	account.threads = []threads.Thread{{ID: "thread-a", Title: "Finished work", Source: "cloud"}}
	account.runs = []threads.Run{
		{ID: "run-1", ThreadID: "thread-a", State: "done", Machine: "deca cloud",
			StartedAt: "2026-12-11T21:58:00Z", EndedAt: "2026-12-11T21:59:00Z"},
	}
	snap := svc.Refresh(context.Background())
	require.Len(t, snap.Sessions, 1)
	require.True(t, snap.Sessions[0].Seen)
}

func TestRefreshAppliesHubStateAndPendingCloudQuestion(t *testing.T) {
	t.Parallel()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/deca/v1/threads/thread-live/state" {
			_, _ = w.Write([]byte(`{"thread_id":"thread-live","run_id":"run-live","state":"waiting","run_state":"waiting","live":true,"attached":true,"pending_question":{"question_id":"q1","method":"session/request_permission","prompt":"Run echo LIVE?","options":[{"option_id":"allow_once","name":"Allow once","kind":"allow_once"},{"option_id":"reject_once","name":"Reject","kind":"reject_once"}]},"queued_prompts":[{"id":"p1","text":"also do this"}]}`))
			return
		}
		w.WriteHeader(http.StatusNotFound)
	}))
	defer srv.Close()
	account := &fakeAccount{
		threads: []threads.Thread{{ID: "thread-live", Title: "Live cloud agent", Source: "cloud"}},
		runs:    []threads.Run{{ID: "run-live", ThreadID: "thread-live", State: "running", Machine: "deca cloud"}},
	}
	svc := New(account, &fakeLocal{}, "here", "", "")
	svc.SetHubClient(cloud.NewClient(srv.URL, "test-key", ""))
	snap := svc.Refresh(context.Background())
	require.Empty(t, snap.AccountErr)
	require.Len(t, snap.Sessions, 1)
	row := snap.Sessions[0]
	require.Equal(t, StateWaiting, row.State, "the hub state makes the card wait")
	require.True(t, row.Live)
	require.True(t, row.Attached)
	require.Equal(t, []string{"also do this"}, row.Queued)
	require.NotNil(t, row.Question)
	require.Equal(t, "q1", row.Question.ID)
	require.Equal(t, "Run echo LIVE?", row.Question.Questions[0].Text)
	require.Equal(t, question.TypeSingleChoice, row.Question.Questions[0].Type)
	require.Len(t, row.Question.Questions[0].Choices, 2)
	require.NotNil(t, row.HubQuestion)

	body := HubAnswerFor(row.HubQuestion, question.Answer{SelectedIDs: []string{"allow_once"}})
	require.Equal(t, "q1", body["question_id"])
	require.Equal(t, "allow_once", body["option_id"])
	require.Equal(t, "accept", body["action"])
}

func TestQuestionFromHubElicitationIsFreeText(t *testing.T) {
	t.Parallel()
	q := cloud.ParseHubQuestion(json.RawMessage(`{"question_id":"e1","method":"elicitation/create","params":{"message":"Name the branch"}}`))
	req := QuestionFromHub(q, "thread-1", "run-1")
	require.NotNil(t, req)
	require.Equal(t, "e1", req.ID)
	require.Equal(t, question.TypeFreeText, req.Questions[0].Type)
	body := HubAnswerFor(q, question.Answer{FillInText: "feat/live"})
	require.Equal(t, "feat/live", body["answer"])
	require.Equal(t, "accept", body["action"])
	require.Equal(t, "e1", body["question_id"])
}

func TestHubViewerQuestionIsReadOnly(t *testing.T) {
	t.Parallel()
	row := Session{ThreadID: "thread-view", Title: "Shared thread"}
	applyHubState(&row, cloud.HubState{
		ThreadID:        "thread-view",
		RunID:           "run-view",
		State:           "waiting",
		Role:            "viewer",
		PendingQuestion: json.RawMessage(`{"question_id":"q1","method":"session/request_permission","prompt":"Allow the upload?"}`),
	})
	require.NotNil(t, row.Question)
	require.Equal(t, StateWaiting, row.State)
	require.False(t, row.MayAnswer(), "a viewer may only read the question")

	member := Session{ThreadID: "thread-live", Title: "Live cloud agent"}
	applyHubState(&member, cloud.HubState{
		ThreadID: "thread-live", RunID: "run-live", State: "waiting", Role: "member",
		PendingQuestion: json.RawMessage(`{"question_id":"q1","method":"session/request_permission","prompt":"Allow the upload?"}`),
	})
	require.True(t, member.MayAnswer(), "a member may answer")
	require.True(t, Session{Title: "Local"}.MayAnswer(), "a local card may be answered here")
}

func TestWaitingAndRunningStayVisibleAfterBeingSeen(t *testing.T) {
	t.Parallel()
	account := &fakeAccount{
		threads: []threads.Thread{{ID: "thread-a", Title: "Still working", Source: "cloud"}},
		runs:    []threads.Run{{ID: "run-1", ThreadID: "thread-a", State: "waiting", Machine: "deca cloud"}},
	}
	svc := New(account, &fakeLocal{}, "here", "", "")
	svc.MarkSeen(Session{ID: "thread-a", State: StateWaiting, RunID: "run-1"})
	snap := svc.Refresh(context.Background())
	require.Len(t, snap.Sessions, 1)
	require.Equal(t, StateWaiting, snap.Sessions[0].State)
}
