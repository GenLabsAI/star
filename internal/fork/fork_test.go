package fork

import (
	"context"
	"database/sql"
	"errors"
	"testing"

	"github.com/charmbracelet/crush/internal/message"
	"github.com/charmbracelet/crush/internal/session"
	"github.com/stretchr/testify/require"
)

// fakeSessions is the conversation service: it knows the sessions a test
// declares and copies a prefix of the transcript into a new one.
type fakeSessions struct {
	known   map[string]session.Session
	getErr  error
	forkErr error
	forks   []forkCall
}

type forkCall struct {
	source string
	upTo   string
}

func (f *fakeSessions) Get(_ context.Context, id string) (session.Session, error) {
	if f.getErr != nil {
		return session.Session{}, f.getErr
	}
	sess, ok := f.known[id]
	if !ok {
		return session.Session{}, sql.ErrNoRows
	}
	return sess, nil
}

func (f *fakeSessions) Fork(_ context.Context, source, upTo, title string) (session.Session, error) {
	if f.forkErr != nil {
		return session.Session{}, f.forkErr
	}
	f.forks = append(f.forks, forkCall{source: source, upTo: upTo})
	if title == "" {
		title = "Fork of " + f.known[source].Title
	}
	forked := session.Session{ID: "fork", Title: title}
	f.known[forked.ID] = forked
	return forked, nil
}

// fakeMessages is the message service: one transcript per session.
type fakeMessages struct {
	bySession map[string][]message.Message
	flushErr  error
	flushes   int
	listErr   error
}

func (f *fakeMessages) FlushAll(context.Context) error {
	f.flushes++
	return f.flushErr
}

func (f *fakeMessages) List(_ context.Context, sessionID string) ([]message.Message, error) {
	if f.listErr != nil {
		return nil, f.listErr
	}
	return f.bySession[sessionID], nil
}

// fakeMonitor is the agent coordinator: it records what a fork settles and
// reports the sessions still running.
type fakeMonitor struct {
	busy    map[string]bool
	settled []string
	err     error
}

func (f *fakeMonitor) ListSettledMessages(_ context.Context, sessionID string) ([]message.Message, error) {
	if f.err != nil {
		return nil, f.err
	}
	f.settled = append(f.settled, sessionID)
	return nil, nil
}

func (f *fakeMonitor) IsSessionBusy(sessionID string) bool { return f.busy[sessionID] }

func testMessage(id string, role message.MessageRole) message.Message {
	return message.Message{
		ID:    id,
		Role:  role,
		Parts: []message.ContentPart{message.TextContent{Text: id}},
	}
}

func hiddenMessage(id string, role message.MessageRole) message.Message {
	msg := testMessage(id, role)
	msg.Parts = []message.ContentPart{message.TextContent{Text: id, Hidden: true}}
	return msg
}

// TestThreadRefusals covers every refusal the shared fork makes, so no
// entry point can answer one of them in its own words.
func TestThreadRefusals(t *testing.T) {
	t.Parallel()

	type world struct {
		sessions *fakeSessions
		messages *fakeMessages
		monitor  *fakeMonitor
	}

	source := session.Session{ID: "source", Title: "Checkout retries"}
	history := []message.Message{
		testMessage("q1", message.User),
		testMessage("a1", message.Assistant),
	}

	cases := []struct {
		name      string
		source    string
		point     string
		running   bool
		messages  []message.Message
		getErr    error
		wantErrs  []string
		wantForks int
	}{
		{
			name:     "no conversation given",
			source:   " ",
			wantErrs: []string{"A conversation is needed to fork."},
		},
		{
			name:     "a conversation that no longer exists",
			source:   "gone",
			wantErrs: []string{`Conversation "gone" was not found.`},
		},
		{
			name:     "a conversation that is still running",
			source:   "source",
			running:  true,
			messages: history,
			wantErrs: []string{"Cannot fork this conversation while it is running. Wait for it to finish, then try again."},
		},
		{
			name:     "a conversation with no history",
			source:   "source",
			wantErrs: []string{"Cannot fork this conversation: it has no messages to fork at yet."},
		},
		{
			name:     "a conversation with no visible message",
			source:   "source",
			messages: []message.Message{testMessage("t1", message.Tool), hiddenMessage("h1", message.User)},
			wantErrs: []string{"Cannot fork this conversation: it has no messages to fork at yet."},
		},
		{
			name:     "a point that is a tool result",
			source:   "source",
			point:    "t1",
			messages: append(history, testMessage("t1", message.Tool)),
			wantErrs: []string{"Cannot fork from that message: it is not a message of this conversation."},
		},
		{
			name:     "a point from another conversation",
			source:   "source",
			point:    "other",
			messages: history,
			wantErrs: []string{"Cannot fork from that message: it is not a message of this conversation."},
		},
		{
			name:      "a whole conversation",
			source:    "source",
			messages:  history,
			wantForks: 1,
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()

			w := world{
				sessions: &fakeSessions{
					known:  map[string]session.Session{"source": source},
					getErr: tc.getErr,
				},
				messages: &fakeMessages{bySession: map[string][]message.Message{"source": tc.messages}},
				monitor:  &fakeMonitor{busy: map[string]bool{}},
			}
			if tc.running {
				w.monitor.busy["source"] = true
			}

			stores := New(w.sessions, w.messages).WithMonitor(w.monitor)
			_, err := Thread(context.Background(), stores, tc.source, tc.point)

			if len(tc.wantErrs) > 0 {
				require.Error(t, err)
				require.Equal(t, tc.wantErrs[0], err.Error(),
					"the refusal must be the shared sentence")
				require.Empty(t, w.sessions.forks, "a refused fork must not make a copy")
				return
			}
			require.NoError(t, err)
			require.Len(t, w.sessions.forks, tc.wantForks)
			require.Equal(t, []string{"source"}, w.monitor.settled,
				"the fork must settle the source before it reads it")
			require.Equal(t, 1, w.messages.flushes)
		})
	}
}

// TestThreadForksAtTheEndOfTheLastTurn pins the default point: the newest
// message the user can see, never a tool result or a hidden message.
func TestThreadForksAtTheEndOfTheLastTurn(t *testing.T) {
	t.Parallel()

	sessions := &fakeSessions{known: map[string]session.Session{"source": {ID: "source", Title: "Checkout retries"}}}
	messages := &fakeMessages{bySession: map[string][]message.Message{
		"source": {
			testMessage("q1", message.User),
			testMessage("a1", message.Assistant),
			testMessage("t1", message.Tool),
			hiddenMessage("h1", message.User),
		},
	}}

	forked, err := Thread(context.Background(), New(sessions, messages), "source", "")
	require.NoError(t, err)
	require.Equal(t, "fork", forked.ID)
	require.Equal(t, "Fork of Checkout retries", forked.Title)
	require.Equal(t, []forkCall{{source: "source", upTo: "a1"}}, sessions.forks)
}

// TestThreadForksAtTheGivenMessage covers the terminal's Fork button, which
// names the message the user clicked.
func TestThreadForksAtTheGivenMessage(t *testing.T) {
	t.Parallel()

	sessions := &fakeSessions{known: map[string]session.Session{"source": {ID: "source", Title: "Checkout retries"}}}
	messages := &fakeMessages{bySession: map[string][]message.Message{
		"source": {
			testMessage("q1", message.User),
			testMessage("a1", message.Assistant),
			testMessage("q2", message.User),
		},
	}}

	_, err := Thread(context.Background(), New(sessions, messages), "source", "a1")
	require.NoError(t, err)
	require.Equal(t, []forkCall{{source: "source", upTo: "a1"}}, sessions.forks)
}

// TestRefusalSentences pins the words. Every platform repeats these strings
// and the tests that drive those platforms compare against them.
func TestRefusalSentences(t *testing.T) {
	t.Parallel()

	cases := []struct {
		refusal Refusal
		want    string
	}{
		{Refusal{Kind: Unknown}, "A conversation is needed to fork."},
		{NotFound("abc"), `Conversation "abc" was not found.`},
		{ErrRunning, "Cannot fork this conversation while it is running. Wait for it to finish, then try again."},
		{ErrCloud, "Cannot fork a conversation that runs on the cloud. Turn cloud mode off, then fork it."},
		{ErrNoHistory, "Cannot fork this conversation: it has no messages to fork at yet."},
		{ErrPoint, "Cannot fork from that message: it is not a message of this conversation."},
	}
	for _, tc := range cases {
		require.Equal(t, tc.want, tc.refusal.Error())
		require.Equal(t, tc.want, Message(tc.refusal), "a refusal reads as itself")
		require.True(t, errors.Is(tc.refusal, tc.refusal))
	}
}

// TestAsRefusalFindsARefusalInWrappedText covers the daemon round trip:
// the sentence crosses as plain text inside a status error.
func TestAsRefusalFindsARefusalInWrappedText(t *testing.T) {
	t.Parallel()

	wrapped := errors.Join(errors.New("failed to fork session: status code 409"),
		errors.New(ErrRunning.Error()))
	refusal, ok := AsRefusal(wrapped)
	require.True(t, ok)
	require.Equal(t, ErrRunning, refusal)

	textOnly := errors.New("status code 404: " + NotFound("abc").Error())
	refusal, ok = AsRefusal(textOnly)
	require.True(t, ok)
	require.Equal(t, NotFound("abc"), refusal)

	require.Equal(t, `Conversation "abc" was not found.`, Message(textOnly),
		"the daemon's text must not be wrapped again")

	_, ok = AsRefusal(errors.New("something else went wrong"))
	require.False(t, ok)
	require.Equal(t, "Failed to fork the conversation: something else went wrong",
		Message(errors.New("something else went wrong")))
}
