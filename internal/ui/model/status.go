package model

import (
	"fmt"
	"image"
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
	// keyed maps the key of each message shown with ShowKeyed to its seq,
	// so Dismiss only clears it while it is still the one on screen.
	keyed map[string]uint64

	// submitHint names what the submit keys do with the next prompt while
	// a turn is running, so the composer says whether a message will steer
	// the turn or wait behind it. It sits where the badge does.
	submitHint string

	// inputMode, yeehaw and permMode drive the mode badge shown before the
	// help hints. Server mode sets nothing: the plain behaviour has no
	// badge, because it is not a mode you enter or leave.
	inputMode uiInputMode
	yeehaw    bool
	place    SessionPlace
	// machine labels the cloud machine a cloud session is attached to,
	// so the badge answers "which machine" and not just "cloud".
	machine  string
	previews int
	permMode permission.Mode
	cloud    bool
	// modeMenu is set where a badge opens the mode menu; modeMenuOpen is
	// set while that menu is open.
	modeMenu, modeMenuOpen bool
	// badgeArea is where the last Draw put a mode badge that opens the
	// mode menu, or empty when it drew none or a message covered it.
	badgeArea image.Rectangle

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

// SetYeehaw sets the yeehaw state used for the mode badge. It is
// orthogonal to the input mode and YOLO state.
func (s *Status) SetYeehaw(yeehaw bool) {
	s.yeehaw = yeehaw
}

// SetModeMenu sets whether the mode badge opens the mode menu, and whether
// that menu is open.
func (s *Status) SetModeMenu(enabled, open bool) {
	s.modeMenu = enabled
	s.modeMenuOpen = open
}

// ModeBadgeContains reports whether x, y lies on the mode badge as last
// drawn, where that badge opens the mode menu.
func (s *Status) ModeBadgeContains(x, y int) bool {
	return image.Pt(x, y).In(s.badgeArea)
}

// modeBadge renders the badge for the current mode. The plain behaviour has
// none: there is no permission mode to announce.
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
	if s.cloud && cloud == "" {
		cloud = t.Status.ModeBadgeCloud.String()
	}
	if s.previews > 0 {
		cloud += fmt.Sprintf(" %d", s.previews)
	}
	switch {
	case s.inputMode == uiInputModePlan:
		return s.renderBadge(t.Status.ModeBadgePlan) + cloud
	case s.yeehaw || s.permMode == permission.ModeYeehaw:
		return s.renderBadge(t.Status.ModeBadgeYeehaw) + cloud
	case s.permMode == permission.ModeSysadmin:
		return s.renderBadge(t.Status.ModeBadgeSysadmin) + cloud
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

// renderBadge renders a mode badge. Where the badge opens the mode menu it
// leads with a caret that points down, and up at the menu while it is open.
func (s *Status) renderBadge(badge lipgloss.Style) string {
	switch {
	case !s.modeMenu:
		return badge.String()
	case s.modeMenuOpen:
		return badge.SetString("▲", badge.Value()).String()
	default:
		return badge.SetString("▼", badge.Value()).String()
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
	s.badgeArea = image.Rectangle{}
	badgeX := area.Min.X + badgeLeftInset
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
			if s.modeMenu {
				s.badgeArea = image.Rect(badgeX, area.Min.Y, badgeX+lipgloss.Width(badge), area.Min.Y+1)
			}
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

	t := s.com.Styles
	var indStyle, msgStyle lipgloss.Style
	// Mode banners lead with the mode badge, drawn where the badge next to
	// the help hints sits so it does not jump when the banner appears or
	// expires.
	modeBanner := false
	switch s.msg.Type {
	case util.InfoTypePlan:
		indStyle, msgStyle, modeBanner = t.Status.ModeBannerPlanBadge, t.Status.ModeBannerPlan, true
	case util.InfoTypeSysadmin:
		indStyle, msgStyle, modeBanner = t.Status.ModeBannerSysadminBadge, t.Status.ModeBannerSysadmin, true
	case util.InfoTypeCode:
		indStyle, msgStyle, modeBanner = t.Status.ModeBannerCodeBadge, t.Status.ModeBannerCode, true
	case util.InfoTypeError:
		indStyle, msgStyle = t.Status.ErrorIndicator, t.Status.ErrorMessage
	case util.InfoTypeWarn:
		indStyle, msgStyle = t.Status.WarnIndicator, t.Status.WarnMessage
	case util.InfoTypeUpdate:
		indStyle, msgStyle = t.Status.UpdateIndicator, t.Status.UpdateMessage
	case util.InfoTypeInfo:
		indStyle, msgStyle = t.Status.InfoIndicator, t.Status.InfoMessage
	case util.InfoTypeSuccess:
		indStyle, msgStyle = t.Status.SuccessIndicator, t.Status.SuccessMessage
	}

	ind := indStyle.String()
	indInset := 0
	// The message covers the badge next to the help hints; a mode banner
	// brings its own, which opens the menu the same way.
	s.badgeArea = image.Rectangle{}
	if modeBanner {
		ind = s.renderBadge(indStyle)
		indInset = badgeLeftInset
		if s.modeMenu {
			s.badgeArea = image.Rect(badgeX, area.Min.Y, badgeX+lipgloss.Width(ind), area.Min.Y+1)
		}
	}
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
