package model

import (
	"context"
	"errors"
	"testing"

	tea "charm.land/bubbletea/v2"
	"github.com/charmbracelet/crush/internal/agent"
	"github.com/charmbracelet/crush/internal/message"
	"github.com/charmbracelet/crush/internal/pubsub"
	"github.com/charmbracelet/crush/internal/review"
	"github.com/charmbracelet/crush/internal/ui/dialog"
	"github.com/stretchr/testify/require"
)

type fakeReviewRun struct {
	session  string
	canceled bool
}

func (r *fakeReviewRun) SessionID() string { return r.session }
func (r *fakeReviewRun) Run() (string, error) {
	return "", nil
}
func (r *fakeReviewRun) Cancel() { r.canceled = true }

type reviewStub struct {
	*testWorkspace
	run *fakeReviewRun
	err error
}

func (w *reviewStub) StartReview(context.Context, string, review.Kind) (agent.ReviewRun, error) {
	if w.err != nil {
		return nil, w.err
	}
	return w.run, nil
}

func newLiveReviewUI(t *testing.T) (*UI, *reviewStub) {
	t.Helper()
	u := NewScreenshotUI(t)
	stub := &reviewStub{
		testWorkspace: u.com.Workspace.(*testWorkspace),
		run:           &fakeReviewRun{session: "review-child"},
	}
	u.com.Workspace = stub
	return u, stub
}

func startedMsg(t *testing.T, cmd tea.Cmd) reviewStartedMsg {
	t.Helper()
	require.NotNil(t, cmd)
	batch, ok := cmd().(tea.BatchMsg)
	require.True(t, ok)
	for _, c := range batch {
		if msg, ok := c().(reviewStartedMsg); ok {
			return msg
		}
	}
	t.Fatal("no reviewStartedMsg in the batch")
	return reviewStartedMsg{}
}

func reviewTextEvent(sessionID, text string) pubsub.Event[message.Message] {
	return pubsub.Event[message.Message]{
		Type: pubsub.UpdatedEvent,
		Payload: message.Message{
			SessionID: sessionID,
			Role:      message.Assistant,
			Parts:     []message.ContentPart{message.TextContent{Text: text}},
		},
	}
}

func TestReviewPaneFillsFromTheLiveStream(t *testing.T) {
	t.Parallel()
	u, stub := newLiveReviewUI(t)

	cmd := u.startReview(review.Changes)
	require.True(t, u.review.running)
	require.True(t, u.status.Reviewing())
	_, ok := u.dialog.Dialog(dialog.ReviewID).(*dialog.Review)
	require.True(t, ok, "the pane opens before the agent starts")

	u.handleReviewStarted(startedMsg(t, cmd))
	require.Equal(t, stub.run.session, u.review.sessionID)

	live := "REVIEW_FINDING {\"severity\":\"major\",\"title\":\"Changed limit breaks caller\",\"file\":\"limits.go\",\"line\":12}\n"
	u.Update(reviewTextEvent(stub.run.session, live))
	pane, _ := u.reviewPane()
	require.Len(t, pane.Findings(), 1)
	require.True(t, pane.Running(), "one finding does not end the review")

	// The service republishes the whole message on every delta; the pane
	// must not double-count the finding.
	u.Update(reviewTextEvent(stub.run.session, live))
	require.Len(t, pane.Findings(), 1)

	u.Update(reviewTextEvent(stub.run.session, live+"\nREVIEW_DONE\n"))
	require.False(t, u.review.running)
	require.True(t, pane.Finished())
	require.True(t, stub.run.canceled, "the done signal stops the agent")
	require.False(t, u.status.Reviewing())

	// The run ending after the done signal is expected cancellation.
	u.handleReviewRunDone(reviewRunDoneMsg{
		seq: u.review.seq, text: live + "\nREVIEW_DONE\n", err: context.Canceled,
	})
	require.True(t, pane.Finished())
	require.Len(t, pane.Findings(), 1)
}

func TestReviewStartErrorShowsInPane(t *testing.T) {
	t.Parallel()
	u, _ := newLiveReviewUI(t)
	u.com.Workspace.(*reviewStub).err = errors.New("provider is unreachable")

	u.handleReviewStarted(startedMsg(t, u.startReview(review.Changes)))
	pane, ok := u.reviewPane()
	require.True(t, ok)
	require.False(t, u.review.running)
	require.False(t, pane.Running())
	require.False(t, u.status.Reviewing())
}

func TestReviewErrorForTooLargeRefusal(t *testing.T) {
	t.Parallel()

	err := &review.TooLargeError{Size: 293 * 1024, Limit: review.MaxDiffBytes}
	msg := reviewError(err)
	require.Contains(t, msg, "293 KB")
	require.Contains(t, msg, "nothing was sent")
}

func TestReviewMessageForAnotherSessionIsIgnored(t *testing.T) {
	t.Parallel()
	u, stub := newLiveReviewUI(t)
	u.handleReviewStarted(startedMsg(t, u.startReview(review.Security)))

	u.Update(reviewTextEvent("some-other-session", "REVIEW_FINDING {\"severity\":\"major\",\"title\":\"Not this review\"}\nREVIEW_DONE\n"))
	pane, _ := u.reviewPane()
	require.Empty(t, pane.Findings())
	require.True(t, u.review.running)
	require.False(t, stub.run.canceled)
}
