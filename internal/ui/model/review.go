package model

import (
	"context"
	"errors"
	"strings"
	"time"

	tea "charm.land/bubbletea/v2"
	"github.com/charmbracelet/crush/internal/agent"
	"github.com/charmbracelet/crush/internal/message"
	"github.com/charmbracelet/crush/internal/review"
	"github.com/charmbracelet/crush/internal/ui/dialog"
	"github.com/charmbracelet/crush/internal/ui/util"
)

// reviewer is what the UI needs from a workspace to run a review. It is a
// type assertion rather than part of workspace.Workspace so an
// implementation without it (client/server mode today) reports that review
// is unavailable instead of failing silently.
type reviewer interface {
	StartReview(ctx context.Context, sessionID string, kind review.Kind) (agent.ReviewRun, error)
}

// reviewTickInterval is how often the status bar is repainted while a
// review runs. The badge derives its spinner frame and elapsed time from
// the clock, so the tick only has to be frequent enough to look alive.
const reviewTickInterval = 120 * time.Millisecond

// reviewState is the UI's view of a review run.
type reviewState struct {
	// seq identifies the run, so a tick or result from a canceled run
	// cannot retire a newer one.
	seq       uint64
	running   bool
	done      bool
	kind      review.Kind
	started   time.Time
	sessionID string
	run       agent.ReviewRun
}

type reviewStartedMsg struct {
	seq uint64
	run agent.ReviewRun
	err error
}

type reviewRunDoneMsg struct {
	seq  uint64
	text string
	err  error
}

type reviewTickMsg struct{ seq uint64 }

// startReview opens the pane immediately, then prepares the hidden review
// agent in a command. The pane is on screen before the first token.
func (m *UI) startReview(kind review.Kind) tea.Cmd {
	if !kind.Valid() {
		return nil
	}
	runner, ok := m.com.Workspace.(reviewer)
	if !ok {
		return util.ReportWarn("Review needs the in-process workspace; it is unavailable in client/server mode.")
	}
	if !m.hasSession() {
		return util.ReportWarn("Start a session before reviewing.")
	}
	if m.review.running {
		return util.ReportWarn("A review is already running.")
	}

	m.dialog.CloseDialog(dialog.ReviewID)
	m.dialog.OpenDialog(dialog.NewReview(m.com, kind))

	m.review.seq++
	m.review.running = true
	m.review.done = false
	m.review.kind = kind
	m.review.started = time.Now()
	m.review.sessionID = ""
	m.review.run = nil
	m.status.SetReview(string(kind), true)

	seq := m.review.seq
	sessionID := m.currentSessionID()
	start := func() tea.Msg {
		run, err := runner.StartReview(context.Background(), sessionID, kind)
		return reviewStartedMsg{seq: seq, run: run, err: err}
	}
	return tea.Batch(start, m.reviewTick(seq))
}

// reviewTick keeps the status bar repainting while a review runs.
func (m *UI) reviewTick(seq uint64) tea.Cmd {
	return tea.Tick(reviewTickInterval, func(time.Time) tea.Msg {
		return reviewTickMsg{seq: seq}
	})
}

// handleReviewTick repaints while the review is still the current run.
func (m *UI) handleReviewTick(msg reviewTickMsg) tea.Cmd {
	if !m.review.running || msg.seq != m.review.seq {
		return nil
	}
	return m.reviewTick(msg.seq)
}

// handleReviewStarted attaches the run's child session and starts it. The
// run is not started until this message lands, so no finding can arrive
// before the UI knows which session to read.
func (m *UI) handleReviewStarted(msg reviewStartedMsg) tea.Cmd {
	if msg.seq != m.review.seq {
		if msg.run != nil {
			msg.run.Cancel()
		}
		return nil
	}
	if msg.err != nil {
		m.review.running = false
		m.review.run = nil
		m.status.SetReview("", false)
		reason := reviewError(msg.err)
		if pane, ok := m.reviewPane(); ok {
			pane.SetError(reason)
		}
		return util.ReportWarn(reason)
	}
	if msg.run == nil {
		m.finishReview()
		return nil
	}
	m.review.sessionID = msg.run.SessionID()
	m.review.run = msg.run
	run := msg.run
	seq := msg.seq
	return func() tea.Msg {
		text, err := run.Run()
		return reviewRunDoneMsg{seq: seq, text: text, err: err}
	}
}

// handleReviewMessage feeds one assistant message from the review child
// session into the pane. The message service publishes the whole message
// on every delta, so a finding line is seen as soon as it is complete.
func (m *UI) handleReviewMessage(payload message.Message) tea.Cmd {
	if !m.review.running || m.review.sessionID == "" || payload.SessionID != m.review.sessionID {
		return nil
	}
	if payload.Role != message.Assistant {
		return nil
	}
	var text strings.Builder
	for _, part := range payload.Parts {
		if tc, ok := part.(message.TextContent); ok && !tc.Hidden {
			text.WriteString(tc.Text)
		}
	}
	m.feedReviewText(text.String())
	return nil
}

// feedReviewText parses complete finding lines and watches for the done
// signal. A done signal stops the run; the pane stays for selection.
func (m *UI) feedReviewText(text string) {
	pane, ok := m.reviewPane()
	if !ok || !m.review.running {
		return
	}
	pane.AddText(text)
	if review.Done(text) {
		m.finishReview()
	}
}

// finishReview marks the pane done and stops the agent. Canceling here is
// intentional: the done signal is the end of the review, so nothing may
// keep reading the tree after the rows become actionable.
func (m *UI) finishReview() {
	if !m.review.running {
		return
	}
	m.review.running = false
	m.review.done = true
	m.status.SetReview("", false)
	if pane, ok := m.reviewPane(); ok {
		pane.SetDone()
	}
	if m.review.run != nil {
		m.review.run.Cancel()
	}
}

// handleReviewRunDone reconciles the run's final text. A run that ends
// without a done signal is still finished; its pane becomes actionable
// rather than staying in "Still reviewing..." forever.
func (m *UI) handleReviewRunDone(msg reviewRunDoneMsg) tea.Cmd {
	if msg.seq != m.review.seq {
		return nil
	}
	m.review.run = nil
	if text := strings.TrimSpace(msg.text); text != "" {
		if pane, ok := m.reviewPane(); ok && m.review.running {
			pane.AddText(text)
			if review.Done(text) {
				m.finishReview()
			}
		}
	}
	if m.review.done {
		// The done signal already stopped the review; a cancellation after
		// it is the expected way the run ends.
		m.review.running = false
		m.status.SetReview("", false)
		return nil
	}
	m.review.running = false
	m.status.SetReview("", false)

	if msg.err != nil && !errors.Is(msg.err, context.Canceled) {
		reason := reviewError(msg.err)
		if pane, ok := m.reviewPane(); ok {
			// Keep any findings already shown; the reason sits above them.
			pane.SetError(reason)
		}
		return util.ReportError(errors.New(reason))
	}
	if pane, ok := m.reviewPane(); ok {
		pane.SetDone()
	}
	findings := m.reviewFindings()
	if len(findings) == 0 {
		return util.ReportInfo("Review complete: no findings.")
	}
	return func() tea.Msg {
		return util.InfoMsg{Type: util.InfoTypeWarn, Msg: "Review complete: " + review.Summary(findings)}
	}
}

// cancelReview stops the running review. The turn machinery is untouched:
// canceling a review must not cancel a coder run the review is unrelated
// to.
func (m *UI) cancelReview() tea.Cmd {
	if m.review.run != nil {
		m.review.run.Cancel()
	}
	m.review.running = false
	m.review.done = false
	m.review.sessionID = ""
	m.review.run = nil
	m.status.SetReview("", false)
	m.dialog.CloseDialog(dialog.ReviewID)
	return util.ReportInfo("Review canceled.")
}

// reviewFix sends exactly the chosen findings back to the coder. It is the
// single path behind Fix Selected and Fix All.
func (m *UI) reviewFix(findings []review.Finding) tea.Cmd {
	if len(findings) == 0 {
		return util.ReportWarn("Select at least one finding, or use Fix All.")
	}
	if m.review.run != nil {
		m.review.run.Cancel()
	}
	m.review.running = false
	m.review.done = false
	m.review.sessionID = ""
	m.review.run = nil
	m.status.SetReview("", false)
	m.dialog.CloseDialog(dialog.ReviewID)

	task := review.FixTask(findings)
	if m.isAgentBusy() {
		// sendMessage queues behind the running turn; say so rather than
		// dropping the task on the floor.
		cmd := m.sendMessage(task)
		return tea.Batch(cmd, util.ReportInfo("Fix task queued behind the running turn."))
	}
	return m.sendMessage(task)
}

func (m *UI) reviewPane() (*dialog.Review, bool) {
	pane, ok := m.dialog.Dialog(dialog.ReviewID).(*dialog.Review)
	return pane, ok
}

func (m *UI) reviewFindings() []review.Finding {
	if pane, ok := m.reviewPane(); ok {
		return pane.Findings()
	}
	return nil
}

// reviewError turns the review package's sentinel failures into words a
// person can act on.
func reviewError(err error) string {
	var tooLarge *review.TooLargeError
	switch {
	case errors.As(err, &tooLarge):
		return tooLarge.Error()
	case errors.Is(err, agent.ErrNothingToReview):
		return "Nothing to review: the working tree has no changes."
	case errors.Is(err, agent.ErrReviewBusy):
		return "A review is already running."
	case errors.Is(err, context.Canceled):
		return "Review canceled."
	case errors.Is(err, context.DeadlineExceeded):
		return "Review timed out."
	default:
		return err.Error()
	}
}
