package model

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"

	tea "charm.land/bubbletea/v2"
	"github.com/charmbracelet/crush/internal/review"
	"github.com/charmbracelet/crush/internal/ui/dialog"
	"github.com/charmbracelet/crush/internal/ui/util"
	"github.com/charmbracelet/crush/internal/workspace"
	"github.com/charmbracelet/x/editor"
)

// reviewDoneMsg carries a finished review back to Update. The review runs on
// a tea.Cmd goroutine, so nothing here touches model state; Update records
// the result and opens the dialog.
type reviewDoneMsg struct {
	result review.Result
	err    error
}

// handleReviewSubmit intercepts /review and /security-review typed in the
// chat input. It reports whether it handled the submission, so an ordinary
// prompt that merely starts with the word is left alone.
func (m *UI) handleReviewSubmit(content string) (bool, tea.Cmd) {
	cmd, ok := review.ParseCommand(content)
	if !ok {
		return false, nil
	}
	return true, m.runReview(cmd.Mode, cmd.Target)
}

// runReview starts a review off the UI goroutine and shows the status-bar
// badge while it runs. The badge is cleared in Update when the result
// arrives, whether it succeeded or not.
func (m *UI) runReview(mode review.Mode, target review.Target) tea.Cmd {
	if m.reviewInFlight {
		return util.ReportInfo("A review is already running…")
	}
	runner, ok := m.com.Workspace.(workspace.Reviewer)
	if !ok {
		return util.ReportError(review.ErrUnavailable)
	}

	m.reviewInFlight = true
	m.status.SetReviewing(true, target.Label())

	return func() tea.Msg {
		result, err := runner.Review(context.Background(), review.Request{Mode: mode, Target: target})
		return reviewDoneMsg{result: result, err: err}
	}
}

// finishReview clears the badge, records the result in the review history
// (which computes the resolved/new/remaining diff) and opens the dialog.
func (m *UI) finishReview(msg reviewDoneMsg) tea.Cmd {
	m.reviewInFlight = false
	m.status.SetReviewing(false, "")

	if msg.err != nil {
		return util.ReportError(reviewFriendlyError(msg.err))
	}

	cmp := m.reviewHistory.Record(msg.result)
	m.dialog.CloseDialog(dialog.ReviewID)
	m.dialog.OpenDialog(dialog.NewReview(m.com, msg.result, cmp, m.com.Workspace.WorkingDir()))

	switch {
	case msg.result.Dropped > 0:
		return util.ReportInfo(fmt.Sprintf("%s · %s", msg.result.Summary(), cmp.Summary()))
	case cmp.Previous == nil:
		return util.ReportInfo(msg.result.Summary())
	default:
		return util.ReportInfo(fmt.Sprintf("Re-review: %s · %s", cmp.Summary(), msg.result.Target.Label()))
	}
}

// reviewFriendlyError turns the reviewer's typed errors into what the user
// can do about them. The unhappy paths are deliberately distinct: "nothing
// to review", "too large", "refused" and "unreadable reply" need different
// responses.
func reviewFriendlyError(err error) error {
	var tooLarge *review.TooLargeError
	switch {
	case errors.As(err, &tooLarge):
		return tooLarge
	case errors.Is(err, review.ErrNoChanges):
		return fmt.Errorf("Nothing to review: %s. Make a change first, or pass a path or range to /review", strings.TrimPrefix(err.Error(), review.ErrNoChanges.Error()+": "))
	case errors.Is(err, review.ErrRefused):
		return errors.New("The model refused to review this target. Nothing was shown. Try a narrower path or a different model")
	case errors.Is(err, review.ErrUnparseable):
		return fmt.Errorf("The model's reply was not valid findings, so nothing was shown. %v", err)
	case errors.Is(err, review.ErrUnavailable):
		return err
	default:
		return err
	}
}

// openReviewEditor jumps to a finding's line in the user's editor. The editor
// takes over the terminal through tea.ExecProcess, the same path the composer
// uses; the dialog is closed first so the screen is not repainted underneath
// the editor.
func (m *UI) openReviewEditor(file string, line int) tea.Cmd {
	path := filepath.Join(m.com.Workspace.WorkingDir(), filepath.FromSlash(file))
	if _, err := os.Stat(path); err != nil {
		// The finding may name a file that was deleted or renamed by the
		// fix; say so rather than opening an empty buffer.
		return util.ReportWarn(fmt.Sprintf("Cannot open %s: %v", file, err))
	}
	cmd, err := editor.Command("star", path, editor.AtPosition(max(1, line), 1))
	if err != nil {
		return util.ReportError(err)
	}
	return tea.ExecProcess(cmd, func(err error) tea.Msg {
		if err != nil {
			return util.InfoMsg{Type: util.InfoTypeError, Msg: err.Error()}
		}
		return nil
	})
}
