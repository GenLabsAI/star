package model

import (
	"context"
	"strings"
	"time"

	tea "charm.land/bubbletea/v2"
	"github.com/charmbracelet/crush/internal/cloud"
	"github.com/charmbracelet/crush/internal/credits"
	"github.com/charmbracelet/crush/internal/message"
	"github.com/charmbracelet/crush/internal/ui/common"
	"github.com/charmbracelet/crush/internal/ui/util"
)

// The Credits readout shows how many Deca credits the signed-in account has
// left, what the run in progress has spent so far, and what the last run
// cost. Every figure is the account's own ledger: the balance is read from
// the account API and a run's cost is the drop between two reads. Nothing
// here is a price estimate, so a figure that cannot be read is shown as
// unknown with a short reason instead of a number.

// creditsRefreshMinGap keeps a burst of finished steps from turning into a
// burst of balance reads. A run refreshes after every step, which is when
// the gateway charges it, so this is a floor on a change-driven refresh,
// not a polling interval.
const creditsRefreshMinGap = 750 * time.Millisecond

// creditsMsg carries one balance read. gen identifies the request so a slow
// answer for an older read cannot overwrite a newer one.
type creditsMsg struct {
	gen     int
	hasCred bool
	left    float64
	err     error
}

// creditsChargeCheckMsg asks for one more read a few seconds after a run
// ends: the gateway charges in the background, so the run's closing read can
// still show the starting balance.
type creditsChargeCheckMsg struct{}

// creditsState is the part of the UI that owns the Credits readout.
type creditsState struct {
	tracker credits.Tracker

	// enabled is set once a read found a credential. Without one Star has
	// no account to show, and the header stays clean while the sidebar
	// carries the one short line.
	enabled bool

	// gen is the newest read issued. Credits answers from older requests
	// are dropped.
	gen int

	// lastRead is when the newest read was issued, for the rate floor.
	lastRead time.Time

	// runEndPending marks a finished run whose closing balance read has not
	// landed yet, so that read closes the run's cost.
	runEndPending bool

	// unknownReported keeps the failure line from repeating on every read.
	unknownReported bool

	// chargeCheck marks the next read as the one that looks for a charge
	// that landed after a run's closing read, and chargeAnchor is the
	// balance that run started from.
	chargeCheck  bool
	chargeAnchor float64
}

// requestCredits returns a command that reads the account balance, or nil
// when a refresh is not due. A forced request always reads: the start of a
// run and the end of one both need the current figure.
func (m *UI) requestCredits(force bool) tea.Cmd {
	if !force && time.Since(m.credits.lastRead) < creditsRefreshMinGap {
		return nil
	}
	m.credits.gen++
	gen := m.credits.gen
	m.credits.lastRead = time.Now()
	return func() tea.Msg {
		apiKey, sessionID := credits.Credentials()
		hasCred := apiKey != "" || sessionID != ""
		ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		left, err := credits.Fetch(ctx, cloud.APIBaseURL(), apiKey, sessionID)
		return creditsMsg{gen: gen, hasCred: hasCred, left: left, err: err}
	}
}

// applyCredits records one balance read and returns the commands its result
// implies: the one-line low balance notice, and the one-line reason when the
// balance cannot be read.
func (m *UI) applyCredits(msg creditsMsg) tea.Cmd {
	if msg.gen != m.credits.gen {
		return nil
	}
	m.credits.enabled = msg.hasCred

	var cmds []tea.Cmd
	if msg.err != nil {
		m.credits.tracker.Fail(credits.Reason(msg.err))
		if !m.credits.unknownReported && !msg.hasCred {
			// Signed out is the one case the user can fix, so say it once.
			m.credits.unknownReported = true
			cmds = append(cmds, util.ReportInfo("Credits unknown: not signed in. Run `star login` to see your balance."))
		}
	} else {
		m.credits.unknownReported = false
		m.credits.tracker.Observe(msg.left)
		if m.credits.tracker.TakeLowNotice() {
			cmds = append(cmds, util.ReportWarn("Low credits: "+
				credits.Format(msg.left)+" left. Runs stop when the balance is used up."))
		}
	}
	if m.credits.runEndPending {
		m.credits.runEndPending = false
		if !m.credits.tracker.EndRun() {
			if anchor, ok := m.credits.tracker.Anchor(); ok {
				m.credits.chargeAnchor = anchor
				cmds = append(cmds, creditsChargeCheck())
			}
		}
	}
	if m.credits.chargeCheck {
		m.credits.chargeCheck = false
		if msg.err == nil && msg.left < m.credits.chargeAnchor {
			m.credits.tracker.SetLastRun(m.credits.chargeAnchor - msg.left)
		}
	}
	return tea.Batch(cmds...)
}

// startCreditsRun anchors a new run to the current balance and reads it
// again, so the run's cost starts from a fresh figure.
func (m *UI) startCreditsRun() tea.Cmd {
	m.credits.tracker.StartRun()
	return m.requestCredits(true)
}

// endCreditsRun closes the run after one closing balance read. The read is
// what makes the run's cost exact, so the tracker closes the run when it
// lands.
func (m *UI) endCreditsRun() tea.Cmd {
	m.credits.runEndPending = true
	return m.requestCredits(true)
}

// creditsChargeCheck waits, once, before looking again for a charge that
// landed after a run's closing read.
func creditsChargeCheck() tea.Cmd {
	return tea.Tick(3*time.Second, func(time.Time) tea.Msg {
		return creditsChargeCheckMsg{}
	})
}

// assistantStepFinished reports whether an update finished an assistant
// reply, which is the moment the gateway charges a step.
func assistantStepFinished(msg message.Message) bool {
	return msg.Role == message.Assistant && msg.IsFinished()
}

// creditsHeader is the compact header segment: the balance, or that it is
// unknown. It is empty until a read has found an account, so a machine that
// never signs in to Star keeps a clean header.
func (m *UI) creditsHeader() string {
	if !m.credits.enabled {
		return ""
	}
	if left, ok := m.credits.tracker.Left(); ok {
		return credits.Format(left) + " credits"
	}
	return "credits unknown"
}

// creditsInfo renders the sidebar section: the balance, what this run has
// spent and what the last one cost, or the one line that says why the
// balance is unknown.
func (m *UI) creditsInfo(width int) string {
	t := m.com.Styles
	title := t.Resource.Heading.Render("Credits")
	title = common.Section(t, title, width)

	var lines []string
	if left, ok := m.credits.tracker.Left(); ok {
		lines = append(lines, t.Resource.AdditionalText.Render(credits.Format(left)+" left"))
		var costs []string
		if spent, ok := m.credits.tracker.Spent(); ok {
			costs = append(costs, "this run "+credits.Format(spent))
		}
		if last, ok := m.credits.tracker.LastRun(); ok {
			costs = append(costs, "last run "+credits.Format(last))
		}
		if len(costs) > 0 {
			lines = append(lines, t.Resource.AdditionalText.Render(strings.Join(costs, " · ")))
		}
	} else {
		reason := m.credits.tracker.Reason()
		if reason == "" {
			reason = "reading"
		}
		lines = append(lines, t.Resource.OfflineIcon.String()+" "+t.Resource.StatusText.Render("unknown · "+reason))
	}
	return title + "\n\n" + strings.Join(lines, "\n")
}
