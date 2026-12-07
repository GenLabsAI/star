package model

import (
	"fmt"
	"strings"
	"time"

	"charm.land/bubbles/v2/help"
	tea "charm.land/bubbletea/v2"
	"charm.land/lipgloss/v2"
	"github.com/charmbracelet/crush/internal/permission"
	"github.com/charmbracelet/crush/internal/ui/common"
	"github.com/charmbracelet/crush/internal/ui/util"
	uv "github.com/charmbracelet/ultraviolet"
	"github.com/charmbracelet/x/ansi"
)

// DefaultStatusTTL is the default time-to-live for status messages.
const DefaultStatusTTL = 5 * time.Second

// badgeLeftInset is the number of cells between the status bar's left edge
// and the mode badge.
const badgeLeftInset = 1

// SessionPlace is where a session's turns run, as the status bar shows
// it.
type SessionPlace string

const (
	// PlaceUnknown means this frontend cannot see the session's record
	// (a remote workspace), so it must not claim a machine.
	PlaceUnknown SessionPlace = ""
	// PlaceLocal means turns run on the machine the user is typing on.
	PlaceLocal SessionPlace = "local"
	// PlaceCloud means turns run on a cloud machine.
	PlaceCloud SessionPlace = "cloud"
)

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

	// inputMode, yolo and yeehaw drive the mode badge shown before the help
	// hints. Yeehaw is a distinct badge from YOLO so an unattended yeehaw
	// run is visually obvious when you return, and the upstream three-mode
	// protocol is tracked alongside for sysadmin.
	inputMode uiInputMode
	yolo      bool
	yeehaw    bool
	place     SessionPlace
	// machine labels the cloud machine a cloud session is attached to,
	// so the badge answers "which machine" and not just "cloud".
	machine  string
	previews int
	permMode permission.Mode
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

// SetMode sets the input mode and permission mode used for the mode badge.
func (s *Status) SetMode(mode uiInputMode, permMode permission.Mode) {
	s.inputMode = mode
	s.permMode = permMode
	s.yolo = permMode == permission.ModeYolo && !s.yeehaw
	s.yeehaw = permMode == permission.ModeYeehaw
}

// SetSessionPlace reports where the current session's prompts run, so the
// status bar can say so: a LOCAL badge, or a CLOUD badge naming the
// machine when the record carries one.
func (s *Status) SetSessionPlace(place SessionPlace, machine string) {
	s.place = place
	s.machine = machine
}

// SetPreviews records how many live previews the session has, so the
// status bar can show their count next to the CLOUD badge.
func (s *Status) SetPreviews(n int) {
	s.previews = n
}

// SetYeehaw sets the yeehaw state used for the mode badge. It is
// orthogonal to the input mode and YOLO state.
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
	// The place badge composes with every other badge: a yolo cloud run
	// shows both, so where the turn executes is never hidden by the
	// autonomy state. It is always shown when known, because "local" and
	// "cloud" are otherwise indistinguishable in the TUI.
	cloud := s.placeBadge()
	if s.previews > 0 {
		cloud += fmt.Sprintf(" %d", s.previews)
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

// placeBadge renders where the session runs, or an empty string when this
// frontend cannot tell.
func (s *Status) placeBadge() string {
	t := s.com.Styles
	switch s.place {
	case PlaceCloud:
		text := "CLOUD"
		if s.machine != "" {
			text += " · " + s.machine
		}
		return t.Status.ModeBadgeCloud.SetString(text).String()
	case PlaceLocal:
		return t.Status.ModeBadgeLocal.String()
	default:
		return ""
	}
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
		if badge != "" {
			// Shrink the hints so the badge does not push them past the
			// status area.
			helpWidth -= lipgloss.Width(badge) + 1 + badgeLeftInset
		}
		s.help.SetWidth(max(0, helpWidth))
		helpView := helpStyle.Render(s.help.View(s.helpKm))
		if badge != "" {
			// Indent the rows after the first so the expanded help lines up
			// with the hints on the badge row.
			indent := strings.Repeat(" ", badgeLeftInset+lipgloss.Width(badge)+1)
			helpView = strings.ReplaceAll(helpView, "\n", "\n"+indent)
			helpView = strings.Repeat(" ", badgeLeftInset) + badge + " " + helpView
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
	// The message takes the row the place badge normally sits on. Keep the
	// badge at the right edge of that same row, or a handoff confirmation
	// hides the CLOUD/LOCAL change it is reporting for its whole TTL.
	place := s.placeBadge()
	placeWidth := 0
	if place != "" {
		placeWidth = lipgloss.Width(place) + badgeLeftInset
	}
	avail := max(0, area.Dx()-indWidth-msgPad-indInset-placeWidth)
	msg := strings.Join(strings.Split(s.msg.Msg, "\n"), " ")
	msg = ansi.Truncate(msg, avail, "…")
	if w := lipgloss.Width(msg); w < avail {
		msg += strings.Repeat(" ", avail-w)
	}
	info := msgStyle.Render(msg)

	line := strings.Repeat(" ", indInset) + ind + info
	if place != "" {
		if gap := area.Dx() - lipgloss.Width(line) - lipgloss.Width(place) - badgeLeftInset; gap > 0 {
			line += strings.Repeat(" ", gap)
		}
		line += strings.Repeat(" ", badgeLeftInset) + place
	}

	// Draw the info message over the help view
	s.msgBlit.draw(scr, area, line)
}

// clearInfoMsgCmd returns a command that clears the info message after the
// given TTL.
func clearInfoMsgCmd(ttl time.Duration) tea.Cmd {
	return tea.Tick(ttl, func(time.Time) tea.Msg {
		return util.ClearStatusMsg{}
	})
}
