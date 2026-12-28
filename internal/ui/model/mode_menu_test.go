package model

import (
	"cmp"
	"errors"
	"fmt"
	"image"
	"strings"
	"testing"
	"time"

	tea "charm.land/bubbletea/v2"
	"github.com/charmbracelet/crush/internal/config"
	"github.com/charmbracelet/crush/internal/permission"
	"github.com/charmbracelet/crush/internal/ui/dialog"
	"github.com/charmbracelet/crush/internal/ui/util"
	"github.com/charmbracelet/x/ansi"
	"github.com/stretchr/testify/require"
)

func TestCurrentMode(t *testing.T) {
	t.Parallel()
	u, _ := newPlanUI(t, "sess-1")
	for _, tc := range []struct {
		mode uiInputMode
		perm permission.Mode
		want dialog.Mode
	}{
		{uiInputModeCode, "", dialog.ModeNone},
		{uiInputModeCode, permission.ModeSysadmin, dialog.ModeSysadmin},
		{uiInputModeCode, permission.ModeYeehaw, dialog.ModeYeehaw},
		{uiInputModePlan, permission.ModeSysadmin, dialog.ModePlan},
	} {
		u.mode = tc.mode
		u.modeCache.set(tc.perm)
		require.Equal(t, tc.want, u.currentMode())
	}
}

// TestSelectMode covers each road through the mode menu: a coding mode
// picked while coding only changes the permission mode, moving between
// planning and coding switches agents too, and picking the active mode turns
// it off. Each lands with the banner of the mode it reached.
func TestSelectMode(t *testing.T) {
	t.Parallel()
	const (
		code, plan               = uiInputModeCode, uiInputModePlan
		plain, yeehaw, sysadmin  = permission.Mode(""), permission.ModeYeehaw, permission.ModeSysadmin
		noSwitch, coder, planner = "", config.AgentCoder, config.AgentPlan
	)
	for _, tc := range []struct {
		name        string
		fromMode    uiInputMode
		fromPerm    permission.Mode
		target      dialog.Mode
		wantMode    uiInputMode
		wantPerm    permission.Mode
		wantSession permission.Mode
		wantYeehaw  bool
		wantAgent   string
		banner      util.InfoType
	}{
		{"code to sysadmin", code, plain, dialog.ModeSysadmin, code, sysadmin, sysadmin, false, noSwitch, util.InfoTypeSysadmin},
		{"code to yeehaw", code, plain, dialog.ModeYeehaw, code, plain, yeehaw, true, noSwitch, util.InfoTypeInfo},
		{"picking sysadmin again turns it off", code, sysadmin, dialog.ModeSysadmin, code, plain, plain, false, noSwitch, util.InfoTypeCode},
		{"sysadmin to plan keeps the permission mode", code, sysadmin, dialog.ModePlan, plan, sysadmin, sysadmin, false, planner, util.InfoTypePlan},
		{"yeehaw to sysadmin", code, yeehaw, dialog.ModeSysadmin, code, sysadmin, sysadmin, false, noSwitch, util.InfoTypeSysadmin},
		{"plan to yeehaw", plan, plain, dialog.ModeYeehaw, code, plain, yeehaw, true, coder, util.InfoTypeInfo},
		{"picking plan again returns to code", plan, sysadmin, dialog.ModePlan, code, sysadmin, sysadmin, false, coder, util.InfoTypeSysadmin},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			u, ws := newPlanUI(t, "sess-1")
			u.mode = tc.fromMode
			u.setPermissionMode(tc.fromPerm)

			info := runSelectMode(t, u, u.selectMode(tc.target))
			require.Equal(t, tc.wantMode, u.mode)
			require.Equal(t, tc.wantPerm, ws.permMode)
			require.Equal(t, tc.wantSession, ws.PermissionSessionMode("sess-1"))
			require.Equal(t, tc.wantYeehaw, u.yeehawActive)
			require.Equal(t, tc.wantAgent, ws.setMainCalledWith)
			require.Equal(t, tc.banner, info.Type)
		})
	}
}

// runSelectMode executes the command tree returned by selectMode and returns
// the InfoMsg banner it announces.
func runSelectMode(t *testing.T, u *UI, cmd tea.Cmd) util.InfoMsg {
	t.Helper()
	var got util.InfoMsg
	var walk func(tea.Cmd)
	walk = func(c tea.Cmd) {
		if c == nil {
			return
		}
		switch msg := c().(type) {
		case tea.BatchMsg:
			for _, sub := range msg {
				walk(sub)
			}
		case modeSwitchedMsg:
			u.modeSwitching = false
			for _, out := range u.applyModeSwitch(msg) {
				walk(out)
			}
		case util.InfoMsg:
			got = msg
		}
	}
	walk(cmd)
	return got
}

func TestSelectModeTurnsTheActiveModeOff(t *testing.T) {
	t.Parallel()
	u, ws := newPlanUI(t, "sess-1")
	u.mode = uiInputModeCode
	seedMode(u, ws, permission.ModeSysadmin)

	banner := u.selectMode(dialog.ModeSysadmin)
	require.NotNil(t, banner)
	info, ok := banner().(util.InfoMsg)
	require.True(t, ok)
	require.Equal(t, util.InfoTypeCode, info.Type)
	require.Empty(t, ws.permMode, "picking the active mode returns to plain coding")
	require.Empty(t, ws.setMainCalledWith, "a permission mode change never switches agents")
}

// The agent cannot switch mid-run, so moving between planning and coding
// waits for it, while a change of permission mode alone does not.
func TestSelectModeWhileAgentBusy(t *testing.T) {
	t.Parallel()
	u, ws := newPlanUI(t, "sess-1")
	u.mode = uiInputModeCode
	ws.agentBusy = true
	u.agentBusyCache.set(true)

	info := u.selectMode(dialog.ModePlan)().(util.InfoMsg)
	require.Equal(t, util.InfoTypeWarn, info.Type)
	require.Equal(t, uiInputModeCode, u.mode)
	require.Empty(t, ws.setMainCalledWith)

	require.NotNil(t, u.selectMode(dialog.ModeSysadmin))
	require.Equal(t, permission.ModeSysadmin, ws.permMode)
}

func TestSelectModeWhileSwitching(t *testing.T) {
	t.Parallel()
	u, ws := newPlanUI(t, "sess-1")
	u.mode = uiInputModeCode
	ws.permMode = ""
	u.modeSwitching = true

	info := u.selectMode(dialog.ModeSysadmin)().(util.InfoMsg)
	require.Equal(t, util.InfoTypeInfo, info.Type)
	require.Empty(t, ws.permMode, "nothing changes under a switch in flight")
}

// newModeMenuTestUI is a chat UI with mouse support whose first frame is
// drawn. The plain behaviour has no mode badge, so the menu opens with its
// key.
func newModeMenuTestUI(t *testing.T) (*UI, *testWorkspace) {
	t.Helper()
	u := newFrameTestUI(t)
	ws := u.com.Workspace.(*testWorkspace)
	u.mouseEnabled = true
	u.View()
	require.True(t, u.status.badgeArea.Empty(), "plain coding shows no permission badge")
	return u, ws
}

// screenPos returns where text first appears on a frame's screen.
func screenPos(t *testing.T, v tea.View, text string) (int, int) {
	t.Helper()
	for y, line := range strings.Split(ansi.Strip(v.Content), "\n") {
		if i := strings.Index(line, text); i >= 0 {
			return ansi.StringWidth(line[:i]), y
		}
	}
	t.Fatalf("%q is not on screen", text)
	return 0, 0
}

// The mode menu lists exactly the three named modes, and the key that opens
// it closes it again.
func TestModeMenuOpensWithTheKey(t *testing.T) {
	t.Parallel()
	u, _ := newModeMenuTestUI(t)

	u.Update(tea.KeyPressMsg{Code: 'm', Mod: tea.ModAlt})
	require.True(t, u.dialog.ContainsDialog(dialog.ModeMenuID))
	v := u.View()
	require.Equal(t, tea.MouseModeAllMotion, v.MouseMode, "the menu follows the pointer")
	plain := ansi.Strip(v.Content)
	for _, name := range []string{"PLAN MODE", "SYSADMIN MODE", "YEEHAW MODE"} {
		require.Contains(t, plain, name)
	}
	require.NotContains(t, plain, "YOLO MODE")
	require.NotContains(t, plain, "NORMAL")
	require.Contains(t, plain, "1-3 pick", "the status bar shows the menu's keys")

	u.Update(tea.KeyPressMsg{Code: tea.KeyEscape})
	require.False(t, u.dialog.ContainsDialog(dialog.ModeMenuID))
}

// Clicking a mode row in the menu picks it.
func TestModeMenuClickToPick(t *testing.T) {
	t.Parallel()
	u, ws := newModeMenuTestUI(t)
	u.focus = uiFocusEditor
	u.Update(tea.KeyPressMsg{Code: 'm', Mod: tea.ModAlt})
	x, y := screenPos(t, u.View(), "YEEHAW MODE")
	u.Update(tea.MouseClickMsg(tea.Mouse{X: x, Y: y, Button: tea.MouseLeft}))

	require.False(t, u.dialog.ContainsDialog(dialog.ModeMenuID))
	require.Equal(t, permission.ModeYeehaw, ws.permMode)
	require.False(t, u.yeehawActive, "with no session yet the horse waits for the first prompt")
	require.Equal(t, uiFocusEditor, u.focus, "the editor stays usable to type the first prompt")
}

// Choosing Plan and Yeehaw from the commands palette must change the mode and
// close the palette, just like sysadmin does.
func TestCommandPaletteModeActions(t *testing.T) {
	t.Parallel()

	u, ws := newModeMenuTestUI(t)
	ws.cfg.Options = &config.Options{TUI: &config.TUIOptions{}}
	cmdDialog, err := dialog.NewCommands(u.com, "", false, false, false, false, nil, nil)
	require.NoError(t, err)
	u.dialog.OpenDialog(cmdDialog)
	runSelectMode(t, u, u.handleDialogAction(dialog.ActionSetModePlan{}))
	require.False(t, u.dialog.ContainsDialog(dialog.CommandsID), "picking plan closes the palette")
	require.Equal(t, uiInputModePlan, u.mode)
	require.Equal(t, config.AgentPlan, ws.setMainCalledWith)

	y, yws := newModeMenuTestUI(t)
	y.focus = uiFocusEditor
	yws.cfg.Options = &config.Options{TUI: &config.TUIOptions{}}
	yDialog, err := dialog.NewCommands(y.com, "", false, false, false, false, nil, nil)
	require.NoError(t, err)
	y.dialog.OpenDialog(yDialog)
	y.handleDialogAction(dialog.ActionSetModeYeehaw{})
	require.False(t, y.dialog.ContainsDialog(dialog.CommandsID), "picking yeehaw closes the palette")
	require.False(t, y.yeehawActive, "with no session yet the horse waits for the first prompt")
	require.Equal(t, permission.ModeYeehaw, yws.permMode,
		"with no session yet, the first session inherits workspace yeehaw")
	require.Equal(t, uiFocusEditor, y.focus)
}

// The menu's key toggles it, and the mode keys keep working while it is
// open: they close it and do what they always do.
func TestModeMenuKeysThroughUpdate(t *testing.T) {
	t.Parallel()
	altM := tea.KeyPressMsg{Code: 'm', Mod: tea.ModAlt}

	u, ws := newModeMenuTestUI(t)
	u.Update(altM)
	require.True(t, u.dialog.ContainsDialog(dialog.ModeMenuID))
	u.Update(altM)
	require.False(t, u.dialog.ContainsDialog(dialog.ModeMenuID), "the key that opens the menu closes it")

	u.Update(altM)
	u.Update(tea.KeyPressMsg{Code: '2', Text: "2"})
	require.False(t, u.dialog.ContainsDialog(dialog.ModeMenuID))
	require.Equal(t, permission.ModeSysadmin, ws.permMode)

	// Plan is the input mode, so picking it starts an agent switch.
	plan, _ := newModeMenuTestUI(t)
	plan.Update(altM)
	plan.Update(tea.KeyPressMsg{Code: '1', Text: "1"})
	require.True(t, plan.modeSwitching, "picking plan switches agents")

	// Shift+tab closes the menu and still flips plan and code. It leaves a
	// named permission mode alone.
	flip, _ := newModeMenuTestUI(t)
	flip.Update(altM)
	flip.Update(tea.KeyPressMsg{Code: tea.KeyTab, Mod: tea.ModShift})
	require.False(t, flip.dialog.ContainsDialog(dialog.ModeMenuID))
	require.True(t, flip.modeSwitching, "the key that closed the menu also flips the input mode")
	require.Empty(t, flip.permModeCached(), "shift+tab does not touch a named mode")
}

func TestModeMenuOnlyWithAnEditor(t *testing.T) {
	t.Parallel()
	u, _ := newModeMenuTestUI(t)
	u.state = uiInitialize
	u.openModeMenu(false)
	require.False(t, u.dialog.ContainsDialog(dialog.ModeMenuID))
}

// defaultModeWorkspace applies writes to default_mode the way a reload of
// the config does, where a project's own default wins over the global one.
type defaultModeWorkspace struct {
	*testWorkspace
	project config.DefaultMode
	err     error
	writes  []string
}

func (w *defaultModeWorkspace) SetConfigField(scope config.Scope, key string, value any) error {
	if w.err != nil {
		return w.err
	}
	w.writes = append(w.writes, fmt.Sprintf("%v %s=%v", scope, key, value))
	w.cfg.Options.DefaultMode = cmp.Or(w.project, config.DefaultMode(value.(string)))
	return nil
}

func newDefaultModeTestUI(t *testing.T, def config.DefaultMode) (*UI, *defaultModeWorkspace) {
	t.Helper()
	u, ws := newModeMenuTestUI(t)
	ws.cfg.Options = &config.Options{DefaultMode: def}
	dws := &defaultModeWorkspace{testWorkspace: ws}
	u.com.Workspace = dws
	return u, dws
}

func TestModeMenuTagsTheConfiguredDefault(t *testing.T) {
	t.Parallel()
	u, _ := newDefaultModeTestUI(t, config.DefaultModeSysadmin)
	u.Update(tea.KeyPressMsg{Code: 'm', Mod: tea.ModAlt})
	_, y := screenPos(t, u.View(), "(default)")
	_, sysadminY := screenPos(t, u.View(), "SYSADMIN MODE")
	require.Equal(t, sysadminY, y)
}

// Shift with a number makes that mode the default: it is saved to the
// global config, the menu stays open with the tag moved, and the mode in
// use does not change.
func TestSetDefaultModeThroughUpdate(t *testing.T) {
	t.Parallel()
	u, ws := newDefaultModeTestUI(t, "")
	u.Update(tea.KeyPressMsg{Code: 'm', Mod: tea.ModAlt})

	_, cmd := u.Update(tea.KeyPressMsg{Code: '3', Text: "#", Mod: tea.ModShift})
	require.Equal(t, []string{fmt.Sprintf("%v options.default_mode=yeehaw", config.ScopeGlobal)}, ws.writes)
	require.True(t, u.dialog.ContainsDialog(dialog.ModeMenuID), "the menu stays open")
	require.Equal(t, dialog.ModeNone, u.currentMode(), "setting the default does not switch modes")
	_, y := screenPos(t, u.View(), "(default)")
	_, yeehawY := screenPos(t, u.View(), "YEEHAW MODE")
	require.Equal(t, yeehawY, y, "the tag moves to the new default")
	require.Contains(t, findInfo(t, cmd).Msg, "starts in Yeehaw mode")
}

func TestSetDefaultModeOverriddenByProject(t *testing.T) {
	t.Parallel()
	u, ws := newDefaultModeTestUI(t, config.DefaultModePlan)
	ws.project = config.DefaultModePlan

	info := u.setDefaultMode(dialog.ModeYeehaw)().(util.InfoMsg)
	require.Equal(t, util.InfoTypeWarn, info.Type)
	require.Contains(t, info.Msg, "Plan mode")
	require.Equal(t, dialog.ModePlan, u.defaultMode())
}

func TestSetDefaultModeWriteFails(t *testing.T) {
	t.Parallel()
	u, ws := newDefaultModeTestUI(t, "")
	ws.err = errors.New("read-only config")

	info := u.setDefaultMode(dialog.ModeSysadmin)().(util.InfoMsg)
	require.Equal(t, util.InfoTypeError, info.Type)
	require.Equal(t, dialog.ModeNone, u.defaultMode())
}

// findInfo runs cmd and returns the status message it reports.
func findInfo(t *testing.T, cmd tea.Cmd) util.InfoMsg {
	t.Helper()
	require.NotNil(t, cmd)
	var found []util.InfoMsg
	var walk func(tea.Msg)
	walk = func(msg tea.Msg) {
		switch msg := msg.(type) {
		case util.InfoMsg:
			found = append(found, msg)
		case tea.BatchMsg:
			for _, c := range msg {
				if c != nil {
					walk(c())
				}
			}
		}
	}
	walk(cmd())
	require.Len(t, found, 1)
	return found[0]
}

func TestSetDefaultModeByShiftClick(t *testing.T) {
	t.Parallel()
	u, ws := newDefaultModeTestUI(t, "")
	u.Update(tea.KeyPressMsg{Code: 'm', Mod: tea.ModAlt})
	x, y := screenPos(t, u.View(), "SYSADMIN MODE")

	click := tea.MouseClickMsg(tea.Mouse{X: x, Y: y, Button: tea.MouseLeft, Mod: tea.ModShift})
	u.Update(click)
	require.Empty(t, ws.writes, "Sysadmin waits for a second request")
	require.Contains(t, ansi.Strip(u.View().Content), "(again to confirm)")
	require.Equal(t, image.Pt(x, y), u.lastActivation.cell)
	require.False(t, u.lastActivation.at.IsZero())
	// Keep the second click within the double-click time on a slow machine.
	u.lastActivation.at = time.Now().Add(time.Hour)
	u.Update(click)
	require.Empty(t, ws.writes, "a habitual double-click does not confirm it")
	u.lastActivation = clickActivation{}
	u.Update(click)
	require.Equal(t, config.DefaultModeSysadmin, ws.cfg.Options.DefaultMode)
	require.True(t, u.dialog.ContainsDialog(dialog.ModeMenuID))
	require.Equal(t, dialog.ModeNone, u.currentMode())
}

// Terminals keep shift+click for their own selection, so a right-click is
// the mouse way to set the default that reliably reaches Star.
func TestSetDefaultModeByRightClick(t *testing.T) {
	t.Parallel()
	u, ws := newDefaultModeTestUI(t, "")
	u.Update(tea.KeyPressMsg{Code: 'm', Mod: tea.ModAlt})
	x, y := screenPos(t, u.View(), "PLAN MODE")

	u.Update(tea.MouseClickMsg(tea.Mouse{X: x, Y: y, Button: tea.MouseRight}))
	require.Equal(t, config.DefaultModePlan, ws.cfg.Options.DefaultMode)
	require.True(t, u.dialog.ContainsDialog(dialog.ModeMenuID))
	require.Equal(t, dialog.ModeNone, u.currentMode())
}

// While the menu is open it asks the terminal to report every key by where
// it sits, which makes its number keys work on any layout, and stops when it
// closes.
func TestModeMenuAsksForKeyPositions(t *testing.T) {
	t.Parallel()
	u, _ := newModeMenuTestUI(t)
	require.Equal(t, tea.KeyboardEnhancements{}, u.View().KeyboardEnhancements)
	u.Update(tea.KeyPressMsg{Code: 'm', Mod: tea.ModAlt})
	ke := u.View().KeyboardEnhancements
	require.True(t, ke.ReportAlternateKeys && ke.ReportAllKeysAsEscapeCodes && ke.ReportAssociatedText)
	u.Update(tea.KeyPressMsg{Code: tea.KeyEscape})
	require.Equal(t, tea.KeyboardEnhancements{}, u.View().KeyboardEnhancements)
}

// Shift and a number picks by where the key sits. Without key positions the
// symbol the terminal types is read as the digit in that spot on a US
// keyboard; with positions, the reported code decides.
func TestModeMenuShiftNumberPicksByPosition(t *testing.T) {
	t.Parallel()
	u, ws := newDefaultModeTestUI(t, "")
	u.Update(tea.KeyPressMsg{Code: 'm', Mod: tea.ModAlt})

	shiftTwo := tea.KeyPressMsg{Code: '2', Text: "@", Mod: tea.ModShift}
	u.Update(shiftTwo)
	require.Empty(t, ws.writes, "Sysadmin waits for a second request")
	u.Update(shiftTwo)
	require.Equal(t, config.DefaultModeSysadmin, ws.cfg.Options.DefaultMode)

	u.Update(tea.KeyboardEnhancementsMsg{Flags: 1})
	u.Update(tea.KeyPressMsg{Code: '#', Text: "#", BaseCode: '3', Mod: tea.ModShift})
	require.Equal(t, config.DefaultModeYeehaw, ws.cfg.Options.DefaultMode, "the key in the 3 spot sets the third mode on any layout")
}
