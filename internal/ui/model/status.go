package model

import (
	"strings"
	"time"

	"charm.land/bubbles/v2/help"
	tea "charm.land/bubbletea/v2"
	"charm.land/lipgloss/v2"
	"github.com/charmbracelet/crush/internal/permission"
	"github.com/charmbracelet/crush/internal/ui/common"
	"github.com/charmbracelet/crush/internal/ui/keyhint"
	"github.com/charmbracelet/crush/internal/ui/util"
	uv "github.com/charmbracelet/ultraviolet"
	"github.com/charmbracelet/x/ansi"
)

// DefaultStatusTTL is the default time-to-live for status messages.
const DefaultStatusTTL = 5 * time.Second

// keyedStatusTTL backstops messages shown with [Status.ShowKeyed], which
// normally stay up until their owner dismisses them.
const keyedStatusTTL = time.Hour

// badgeLeftInset is the number of cells between the status bar's left edge
// and the mode badge.
const badgeLeftInset = 1

// Status is the status bar and help model.
type Status struct {
	com      *common.Common
	hideHelp bool
	help     help.Model
	helpKm   help.KeyMap
	msg      util.InfoMsg
	helpBlit styledBlit
	msgBlit  styledBlit

	// msgSeq identifies the message on screen; expiry timers carry it.
	msgSeq uint64
	// keyed maps the key of each message shown with ShowKeyed to its seq,
	// so Dismiss only clears it while it is still the one on screen.
	keyed map[string]uint64

	// submitHint names what the submit keys do with the next prompt while
	// a turn is running, so the composer says whether a message will steer
	// the turn or wait behind it. It sits where the badge does.
	submitHint string

	// inputMode, yolo and yeehaw drive the mode badge shown before the help
	// hints. Yeehaw is a distinct badge from YOLO so an unattended yeehaw
	// run is visually obvious when you return, and the upstream three-mode
	// protocol is tracked alongside for sysadmin.
	inputMode uiInputMode
	yolo      bool
	yeehaw    bool
	cloud     bool
	permMode  permission.Mode

	// reviewing is the live review indicator. Unlike a toast it does not
	// expire: it is on screen exactly as long as the review runs, and the
	// elapsed time comes from the clock, so a repaint is enough to move it.
	reviewing     bool
	reviewLabel   string
	reviewStarted time.Time
}

// reviewSpinnerFrames animate the review badge.
var reviewSpinnerFrames = []string{"⠋", "⠙", "⠹", "⠸", "⠼", "⠴", "⠦", "⠧", "⠇", "⠏"}

// SetReview turns the review indicator on or off. label names what is
// being reviewed, e.g. "changes".
func (s *Status) SetReview(label string, running bool) {
	if running && !s.reviewing {
		s.reviewStarted = time.Now()
	}
	s.reviewing = running
	s.reviewLabel = label
	if !running {
		s.reviewStarted = time.Time{}
	}
}

// Reviewing reports whether the review indicator is on, which tests use to
// assert the running state without reading the screen.
func (s *Status) Reviewing() bool { return s.reviewing }

// reviewBadge renders the running review indicator, or nothing.
func (s *Status) reviewBadge() string {
	if !s.reviewing {
		return ""
	}
	frame := reviewSpinnerFrames[time.Now().UnixNano()/int64(80*time.Millisecond)%int64(len(reviewSpinnerFrames))]
	label := strings.ToUpper(s.reviewLabel)
	if label == "" {
		label = "CHANGES"
	}
	text := frame + " REVIEWING " + label
	if !s.reviewStarted.IsZero() {
		text += " " + time.Since(s.reviewStarted).Round(time.Second).String()
	}
	return s.com.Styles.Status.ModeBadgeReview.Render(text)
}

// NewStatus creates a new status bar and help model.
func NewStatus(com *common.Common, km help.KeyMap) *Status {
	s := new(Status)
	s.com = com
	s.help = help.New()
	s.help.Styles = com.Styles.Help
	s.helpKm = km
	return s
}

// Show puts msg on screen and returns the command that retires it once its
// TTL, or [DefaultStatusTTL] if unset, has passed.
func (s *Status) Show(msg util.InfoMsg) tea.Cmd {
	ttl := msg.TTL
	if ttl <= 0 {
		ttl = DefaultStatusTTL
	}
	s.msg = msg
	s.msgSeq++
	seq := s.msgSeq
	return tea.Tick(ttl, func(time.Time) tea.Msg {
		return util.ClearStatusMsg{Seq: seq}
	})
}

// ClearInfoMsg clears the message on screen if seq still identifies it.
func (s *Status) ClearInfoMsg(seq uint64) {
	if seq == s.msgSeq {
		s.msg = util.InfoMsg{}
	}
}

// ShowKeyed puts msg on screen until [Status.Dismiss] is called with the
// same key, with an hour as a backstop when msg carries no TTL.
func (s *Status) ShowKeyed(key string, msg util.InfoMsg) tea.Cmd {
	if msg.TTL <= 0 {
		msg.TTL = keyedStatusTTL
	}
	cmd := s.Show(msg)
	if s.keyed == nil {
		s.keyed = make(map[string]uint64)
	}
	s.keyed[key] = s.msgSeq
	return cmd
}

// Dismiss clears the message shown under key, unless another message has
// replaced it since.
func (s *Status) Dismiss(key string) {
	seq, ok := s.keyed[key]
	if !ok {
		return
	}
	delete(s.keyed, key)
	s.ClearInfoMsg(seq)
}

// SetMode sets the input mode and permission mode used for the mode badge.
func (s *Status) SetMode(mode uiInputMode, permMode permission.Mode) {
	s.inputMode = mode
	s.permMode = permMode
	s.yolo = permMode == permission.ModeYolo && !s.yeehaw
	s.yeehaw = permMode == permission.ModeYeehaw
}

// SetSubmitHint sets the steer/queue hint shown before the help hints.
// Empty hides it.
func (s *Status) SetSubmitHint(hint string) {
	s.submitHint = hint
}

// SetCloudMode reports whether the current session's prompts run on a
// cloud machine; when true the status bar shows a CLOUD badge.
func (s *Status) SetCloudMode(cloud bool) {
	s.cloud = cloud
}

// SetYeehaw sets the yeehaw state used for the mode badge. It is orthogonal
// to the input mode and YOLO state.
func (s *Status) SetYeehaw(yeehaw bool) {
	s.yeehaw = yeehaw
}

// modeBadge renders the badge for the current mode, or an empty string in
// the default coding mode.
func (s *Status) modeBadge() string {
	t := s.com.Styles
	// Mirror the editor prompt precedence: planning wins over YOLO, which
	// can be carried into plan mode. Yeehaw is its own badge so an
	// unattended run is visually obvious when you return.
	// Cloud mode composes with every other badge: a yolo cloud run shows
	// both, so the remote-execution state is never hidden by the
	// autonomy state.
	cloud := ""
	if s.cloud {
		cloud = t.Status.ModeBadgeCloud.String()
	}
	if s.inputMode == uiInputModePlan {
		return t.Status.ModeBadgePlan.String() + cloud
	}
	if s.yeehaw || s.permMode == permission.ModeYeehaw {
		return t.Status.ModeBadgeYeehaw.String() + cloud
	}
	if s.yolo || s.permMode == permission.ModeYolo {
		return t.Status.ModeBadgeYolo.String() + cloud
	}
	if s.permMode == permission.ModeSysadmin {
		return t.Status.ModeBadgeSysadmin.String() + cloud
	}
	return cloud
}

// SetWidth sets the width of the status bar and help view.
func (s *Status) SetWidth(width int) {
	helpStyle := s.com.Styles.Status.Help
	horizontalPadding := helpStyle.GetPaddingLeft() + helpStyle.GetPaddingRight()
	s.help.SetWidth(width - horizontalPadding)
}

// ShowingAll returns whether the full help view is shown.
func (s *Status) ShowingAll() bool {
	return s.help.ShowAll
}

// ToggleHelp toggles the full help view.
func (s *Status) ToggleHelp() {
	s.help.ShowAll = !s.help.ShowAll
}

// SetHideHelp sets whether the app is on the onboarding flow.
func (s *Status) SetHideHelp(hideHelp bool) {
	s.hideHelp = hideHelp
}

// Draw draws the status bar onto the screen.
func (s *Status) Draw(scr uv.Screen, area uv.Rectangle) {
	if !s.hideHelp {
		helpStyle := s.com.Styles.Status.Help
		helpWidth := area.Dx() - helpStyle.GetPaddingLeft() - helpStyle.GetPaddingRight()
		badge := s.modeBadge()
		if review := s.reviewBadge(); review != "" {
			badge = review + badge
		}
		// The submit hint shares the badge's slot: while a turn runs it
		// answers the one question the composer leaves open, whether the
		// next message steers the turn or waits behind it.
		lead := badge
		if s.submitHint != "" {
			hint := s.com.Styles.Help.ShortKey.Render(s.submitHint)
			if lead != "" {
				lead = hint + " " + lead
			} else {
				lead = hint
			}
		}
		if lead != "" {
			// Shrink the hints so the lead does not push them past the
			// status area.
			helpWidth -= lipgloss.Width(lead) + 1 + badgeLeftInset
		}
		s.help.SetWidth(max(0, helpWidth))
		helpView := helpStyle.Render(s.help.View(keyhint.Wrap(s.helpKm)))
		if lead != "" {
			// Indent the rows after the first so the expanded help lines up
			// with the hints on the lead row.
			indent := strings.Repeat(" ", badgeLeftInset+lipgloss.Width(lead)+1)
			helpView = strings.ReplaceAll(helpView, "\n", "\n"+indent)
			helpView = strings.Repeat(" ", badgeLeftInset) + lead + " " + helpView
		}
		s.helpBlit.draw(scr, area, helpView)
	}

	// Render notifications
	if s.msg.IsEmpty() {
		return
	}

	var indStyle lipgloss.Style
	var msgStyle lipgloss.Style
	// Mode banners show the same badge that sits next to the help hints, so
	// they honor the same left inset to keep the indicator from jumping when
	// the banner appears or expires.
	indInset := 0
	switch s.msg.Type {
	case util.InfoTypePlan:
		indStyle = s.com.Styles.Status.ModeBannerPlanBadge
		msgStyle = s.com.Styles.Status.ModeBannerPlan
		indInset = badgeLeftInset
	case util.InfoTypeYolo:
		indStyle = s.com.Styles.Status.ModeBannerYoloBadge
		msgStyle = s.com.Styles.Status.ModeBannerYolo
		indInset = badgeLeftInset
	case util.InfoTypeSysadmin:
		indStyle = s.com.Styles.Status.ModeBannerSysadminBadge
		msgStyle = s.com.Styles.Status.ModeBannerSysadmin
		indInset = badgeLeftInset
	case util.InfoTypeCode:
		indStyle = s.com.Styles.Status.ModeBannerCodeBadge
		msgStyle = s.com.Styles.Status.ModeBannerCode
		indInset = badgeLeftInset
	case util.InfoTypeError:
		indStyle = s.com.Styles.Status.ErrorIndicator
		msgStyle = s.com.Styles.Status.ErrorMessage
	case util.InfoTypeWarn:
		indStyle = s.com.Styles.Status.WarnIndicator
		msgStyle = s.com.Styles.Status.WarnMessage
	case util.InfoTypeUpdate:
		indStyle = s.com.Styles.Status.UpdateIndicator
		msgStyle = s.com.Styles.Status.UpdateMessage
	case util.InfoTypeInfo:
		indStyle = s.com.Styles.Status.InfoIndicator
		msgStyle = s.com.Styles.Status.InfoMessage
	case util.InfoTypeSuccess:
		indStyle = s.com.Styles.Status.SuccessIndicator
		msgStyle = s.com.Styles.Status.SuccessMessage
	}

	ind := indStyle.String()
	indWidth := lipgloss.Width(ind)
	msgPad := msgStyle.GetPaddingLeft() + msgStyle.GetPaddingRight()
	avail := max(0, area.Dx()-indWidth-msgPad-indInset)
	msg := strings.Join(strings.Split(s.msg.Msg, "\n"), " ")
	msg = ansi.Truncate(msg, avail, "…")
	if w := lipgloss.Width(msg); w < avail {
		msg += strings.Repeat(" ", avail-w)
	}
	info := msgStyle.Render(msg)

	// Draw the info message over the help view
	s.msgBlit.draw(scr, area, strings.Repeat(" ", indInset)+ind+info)
}

// clearInfoMsgCmd returns a command that clears the info message after the
// given TTL.
func clearInfoMsgCmd(ttl time.Duration) tea.Cmd {
	return tea.Tick(ttl, func(time.Time) tea.Msg {
		return util.ClearStatusMsg{}
	})
}
