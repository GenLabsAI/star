package model

import (
	"errors"
	"testing"

	"github.com/charmbracelet/crush/internal/config"
	"github.com/charmbracelet/crush/internal/permission"
	"github.com/charmbracelet/crush/internal/ui/dialog"
	"github.com/charmbracelet/crush/internal/ui/util"
	"github.com/stretchr/testify/require"
)

func TestModeSwitchKeepsPermissionChangedMeanwhile(t *testing.T) {
	t.Parallel()
	u, ws := newPlanUI(t, "sess-1")
	u.mode = uiInputModeCode
	seedMode(u, ws, permission.ModeSysadmin)

	cmd := u.selectMode(dialog.ModePlan)
	// As when another client changes the shared mode.
	u.setPermissionMode(permission.ModeYeehaw)
	applyModeSwitchMsg(u, cmd)
	require.Equal(t, uiInputModePlan, u.mode)
	require.Equal(t, permission.ModeYeehaw, ws.permMode)
}

func TestPermissionTogglesWaitForModeSwitch(t *testing.T) {
	t.Parallel()
	u, ws := newPlanUI(t, "sess-1")
	u.mode = uiInputModeCode
	seedMode(u, ws, permission.ModeYeehaw)
	u.modeSwitching = true

	info, ok := u.togglePermissionMode(permission.ModeSysadmin)().(util.InfoMsg)
	require.True(t, ok)
	require.Equal(t, util.InfoTypeInfo, info.Type)
	require.Equal(t, permission.ModeYeehaw, ws.permMode)
}

func TestFailedModeSwitchKeepsPlanMode(t *testing.T) {
	t.Parallel()
	u, ws := newPlanUI(t, "sess-1")
	ws.setMainErr = errors.New("boom")
	cmds := applyModeSwitchMsg(u, u.selectMode(dialog.ModeSysadmin))
	require.Equal(t, uiInputModePlan, u.mode)
	require.Len(t, cmds, 1)
	info, ok := cmds[0]().(util.InfoMsg)
	require.True(t, ok)
	require.Equal(t, util.InfoTypeError, info.Type)
}

func TestSelectingSysadminSetsPermissionBeforeAgentSwitch(t *testing.T) {
	t.Parallel()
	u, ws := newPlanUI(t, "sess-1")
	applyModeSwitchMsg(u, u.selectMode(dialog.ModeSysadmin))
	require.Equal(t, uiInputModeCode, u.mode)
	require.Equal(t, config.AgentCoder, ws.setMainCalledWith)
	require.Equal(t, permission.ModeSysadmin, ws.permAtSetMain)
	require.Equal(t, permission.ModeSysadmin, ws.permMode)
}

func TestPlanHandoffKeepsSysadmin(t *testing.T) {
	t.Parallel()
	u, ws := newPlanUI(t, "sess-1")
	u.setPermissionMode(permission.ModeSysadmin)
	u.openPlanHandoff()
	applyModeSwitchMsg(u, u.activeInline.(*dialog.PlanHandoffInline).OnConfirm())
	require.Equal(t, permission.ModeSysadmin, ws.permMode)
}

func TestToggleSysadminStaysInPlanMode(t *testing.T) {
	t.Parallel()
	u, ws := newPlanUI(t, "sess-1")
	u.handleDialogAction(dialog.ActionToggleSysadminMode{})
	require.Equal(t, uiInputModePlan, u.mode)
	require.Equal(t, permission.ModeSysadmin, ws.permMode)
	require.Empty(t, ws.setMainCalledWith)
}

func TestSessionChangeDuringModeSwitchResetsMode(t *testing.T) {
	t.Parallel()
	u, ws := newPlanUI(t, "sess-1")
	ws.cfg.Options = &config.Options{DefaultMode: config.DefaultModePlan}
	u.mode = uiInputModePlan

	first := u.selectMode(dialog.ModeSysadmin)
	require.Nil(t, u.resetPlanModeState(), "the switch in flight goes first")
	cmds := applyModeSwitchMsg(u, first)
	require.True(t, u.modeSwitching, "the reset follows")
	applyModeSwitchMsg(u, cmds[len(cmds)-1])
	require.Equal(t, uiInputModePlan, u.mode)
	require.False(t, u.resetModeAfterSwitch)
}

func TestToggleInputModeFlipsPlanAndCode(t *testing.T) {
	t.Parallel()
	u, _ := newPlanUI(t, "sess-1")
	u.mode = uiInputModeCode
	applyModeSwitchMsg(u, u.toggleInputMode())
	require.Equal(t, uiInputModePlan, u.mode)
	applyModeSwitchMsg(u, u.toggleInputMode())
	require.Equal(t, uiInputModeCode, u.mode)
}
