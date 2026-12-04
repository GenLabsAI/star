package dialog

import (
	"image"
	"strconv"
	"strings"
	"testing"

	tea "charm.land/bubbletea/v2"
	"github.com/charmbracelet/crush/internal/permission"
	"github.com/charmbracelet/crush/internal/ui/common"
	"github.com/charmbracelet/crush/internal/ui/styles"
	uv "github.com/charmbracelet/ultraviolet"
	"github.com/charmbracelet/x/ansi"
	"github.com/stretchr/testify/require"
)

func newTestPermissions(t *testing.T) *Permissions {
	t.Helper()
	return newTestPermissionsWithDanger(t, "")
}

// newTestPermissionsWithDanger builds a dialog for a request flagged with
// the given danger reason. An empty reason means an ordinary request.
func newTestPermissionsWithDanger(t *testing.T, danger string) *Permissions {
	t.Helper()
	s := styles.CharmtonePantera()
	com := &common.Common{Styles: &s}
	perm := permission.PermissionRequest{
		ID:         "perm-test",
		ToolCallID: "tool-call-test",
		ToolName:   "bash",
		Danger:     danger,
	}
	return NewPermissions(com, perm)
}

// TestPermissions_ActionKeysResolve verifies that action keys produce the
// correct permission response.
func TestPermissions_ActionKeysResolve(t *testing.T) {
	t.Parallel()

	tests := []struct {
		key    tea.KeyPressMsg
		action PermissionAction
	}{
		{keyMsg('a'), PermissionAllow},
		{keyMsg('A'), PermissionAllow},
		{keyMsg('d'), PermissionDeny},
		{keyMsg('D'), PermissionDeny},
		{keyMsg('s'), PermissionAllowForSession},
		{keyMsg('S'), PermissionAllowForSession},
	}

	for _, tc := range tests {
		p := newTestPermissions(t)
		action := p.HandleMsg(tc.key)
		resp, ok := action.(ActionPermissionResponse)
		require.Truef(t, ok, "key %q should produce ActionPermissionResponse", tc.key.Text)
		require.Equal(t, tc.action, resp.Action)
	}
}

// TestPermissions_NavigationCyclesOptions verifies that tab and arrow keys
// cycle through the three permission options.
func TestPermissions_NavigationCyclesOptions(t *testing.T) {
	t.Parallel()

	p := newTestPermissions(t)
	require.Equal(t, 0, p.selectedOption)

	// Tab cycles forward.
	p.HandleMsg(tea.KeyPressMsg{Code: tea.KeyTab})
	require.Equal(t, 1, p.selectedOption)

	p.HandleMsg(tea.KeyPressMsg{Code: tea.KeyTab})
	require.Equal(t, 2, p.selectedOption)

	// Wrap around.
	p.HandleMsg(tea.KeyPressMsg{Code: tea.KeyTab})
	require.Equal(t, 0, p.selectedOption)

	// Left cycles backward.
	p.HandleMsg(keyMsg('h'))
	require.Equal(t, 2, p.selectedOption)
}

// TestPermissions_EnterConfirmsSelection verifies that enter confirms the
// currently selected option.
func TestPermissions_EnterConfirmsSelection(t *testing.T) {
	t.Parallel()

	p := newTestPermissions(t)
	p.selectedOption = 1 // Allow for session.

	action := p.HandleMsg(tea.KeyPressMsg{Code: tea.KeyEnter})
	resp, ok := action.(ActionPermissionResponse)
	require.True(t, ok)
	require.Equal(t, PermissionAllowForSession, resp.Action)
}

// TestPermissions_DefaultSelectionAvoidsApprovingDangerousRequests verifies
// that an ordinary request starts on Allow while a dangerous one starts on
// Deny, so a reflexive enter refuses instead of approving.
func TestPermissions_DefaultSelectionAvoidsApprovingDangerousRequests(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name   string
		danger string
		action PermissionAction
	}{
		{"ordinary request", "", PermissionAllow},
		{"dangerous request", "sudo", PermissionDeny},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()

			p := newTestPermissionsWithDanger(t, tc.danger)
			require.Equal(t, optionIndex(tc.action), p.selectedOption)

			// The selection is only meaningful if confirming it lands on
			// the matching action.
			action := p.HandleMsg(tea.KeyPressMsg{Code: tea.KeyEnter})
			resp, ok := action.(ActionPermissionResponse)
			require.True(t, ok)
			require.Equal(t, tc.action, resp.Action)
		})
	}
}

// TestPermissions_CtrlYDoesNotRespond verifies that ctrl+y, the global
// yolo-mode toggle, does not resolve the dialog. Dialogs see keys before
// the global handler, so accepting it here would silently approve whatever
// is on screen.
func TestPermissions_CtrlYDoesNotRespond(t *testing.T) {
	t.Parallel()

	for _, danger := range []string{"", "sudo"} {
		p := newTestPermissionsWithDanger(t, danger)
		action := p.HandleMsg(tea.KeyPressMsg{Code: 'y', Mod: tea.ModCtrl})
		require.Nil(t, action, "ctrl+y should not resolve the permission dialog")
	}
}

// TestPermissions_DangerousButtonsLookDifferent verifies that the approving
// buttons are styled distinctly on a dangerous request, so the prompt does
// not look identical to a routine one.
func TestPermissions_DangerousButtonsLookDifferent(t *testing.T) {
	t.Parallel()

	ordinary := newTestPermissionsWithDanger(t, "")
	dangerous := newTestPermissionsWithDanger(t, "sudo")

	// Compare the same selection so only the danger styling differs.
	ordinary.selectedOption = optionIndex(PermissionAllow)
	dangerous.selectedOption = optionIndex(PermissionAllow)

	require.NotEqual(t, ordinary.buttonBlock(80, false).view, dangerous.buttonBlock(80, false).view)
}

// TestPermissions_EscapeDenies verifies that escape denies the request.
func TestPermissions_EscapeDenies(t *testing.T) {
	t.Parallel()

	p := newTestPermissions(t)
	action := p.HandleMsg(tea.KeyPressMsg{Code: tea.KeyEscape})
	resp, ok := action.(ActionPermissionResponse)
	require.True(t, ok)
	require.Equal(t, PermissionDeny, resp.Action)
}

// TestPermissions_TallerViewportClampsOffset verifies that growing the
// dialog's height while scrolled to the bottom does not leave the viewport
// scrolled past the end with blank rows under the content.
func TestPermissions_TallerViewportClampsOffset(t *testing.T) {
	t.Parallel()
	s := styles.CharmtonePantera()
	com := &common.Common{Styles: &s}
	lines := make([]string, 200)
	for i := range lines {
		lines[i] = "line " + strconv.Itoa(i)
	}
	p := NewPermissions(com, permission.PermissionRequest{
		ID:          "perm-test",
		ToolName:    "custom_tool",
		Description: strings.Join(lines, "\n"),
	})

	p.Draw(uv.NewScreenBuffer(250, 25), image.Rect(0, 0, 250, 25))
	p.viewport.GotoBottom()
	p.Draw(uv.NewScreenBuffer(250, 60), image.Rect(0, 0, 250, 60))

	maxOffset := max(0, p.viewport.TotalLineCount()-p.viewport.Height())
	require.LessOrEqual(t, p.viewport.YOffset(), maxOffset)
}

// cellText returns the plain text occupying width cells starting at column x
// of a rendered row.
func cellText(t *testing.T, row string, x, width int) string {
	t.Helper()
	plain := ansi.Strip(row)
	var (
		col int
		out strings.Builder
	)
	for _, r := range plain {
		w := ansi.StringWidth(string(r))
		if col >= x && col+w <= x+width {
			out.WriteRune(r)
		}
		col += w
	}
	return out.String()
}

// TestPermissions_ButtonsAreClickableWhereTheyAreDrawn pins the mouse path:
// every button's hit rectangle must sit exactly on the cells the button is
// painted on, a click there must answer the request, and a click anywhere
// else must not.
func TestPermissions_ButtonsAreClickableWhereTheyAreDrawn(t *testing.T) {
	t.Parallel()

	s := styles.CharmtonePantera()
	com := &common.Common{Styles: &s}

	for _, size := range []image.Point{{X: 140, Y: 45}, {X: 100, Y: 30}} {
		area := image.Rect(0, 0, size.X, size.Y)
		p := NewPermissions(com, permission.PermissionRequest{
			ID: "perm-test", ToolCallID: "tool-call-test", ToolName: "bash",
		})
		screen := uv.NewScreenBuffer(size.X, size.Y)
		p.Draw(screen, area)

		require.Len(t, p.buttonHits, len(permissionOptions))
		rows := strings.Split(screen.Render(), "\n")
		for i, rect := range p.buttonHits {
			require.Truef(t, rect.In(area), "button %d rect %v must be on screen", i, rect)
			require.Contains(t, cellText(t, rows[rect.Min.Y], rect.Min.X, rect.Dx()), permissionOptions[i].text,
				"button %d hit rect must cover its label at %dx%d", i, size.X, size.Y)
		}

		for i, rect := range p.buttonHits {
			action := p.HandleMsg(tea.MouseClickMsg{
				Button: tea.MouseLeft,
				X:      rect.Min.X + rect.Dx()/2,
				Y:      rect.Min.Y,
			})
			resp, ok := action.(ActionPermissionResponse)
			require.Truef(t, ok, "clicking button %d must answer the request", i)
			require.Equal(t, permissionOptions[i].action, resp.Action)
		}

		require.Nil(t, p.HandleMsg(tea.MouseClickMsg{Button: tea.MouseLeft, X: area.Min.X, Y: area.Min.Y}),
			"a click outside the buttons must not answer the request")
		require.Nil(t, p.HandleMsg(tea.MouseClickMsg{Button: tea.MouseRight, X: p.buttonHits[0].Min.X, Y: p.buttonHits[0].Min.Y}),
			"a right click must not answer the request")
	}
}

// TestPermissions_HoverTracksButtonUnderPointer verifies the buttons know
// which one the pointer is over, so Draw can highlight it.
func TestPermissions_HoverTracksButtonUnderPointer(t *testing.T) {
	t.Parallel()

	s := styles.CharmtonePantera()
	com := &common.Common{Styles: &s}
	p := NewPermissions(com, permission.PermissionRequest{
		ID: "perm-test", ToolCallID: "tool-call-test", ToolName: "bash",
	})
	area := image.Rect(0, 0, 140, 45)
	p.Draw(uv.NewScreenBuffer(140, 45), area)

	for i, rect := range p.buttonHits {
		p.HandleMsg(tea.MouseMotionMsg{X: rect.Min.X + 1, Y: rect.Min.Y})
		require.Equal(t, i, p.hoveredOption())
	}

	p.HandleMsg(tea.MouseMotionMsg{X: area.Max.X - 1, Y: area.Min.Y})
	require.Equal(t, -1, p.hoveredOption())
	require.True(t, p.HandlesHover())

	// Diff prompts skip hover: they are the expensive redraw, and a click
	// still works there.
	edit := NewPermissions(com, permission.PermissionRequest{
		ID: "perm-edit", ToolCallID: "tool-call-edit", ToolName: "edit",
	})
	require.False(t, edit.HandlesHover())
}

// TestPermissions_StackedButtonsRemainClickable covers the narrow dialog
// where the button row does not fit and the buttons stack, so the per-line
// centering the hit rects mirror is exercised.
func TestPermissions_StackedButtonsRemainClickable(t *testing.T) {
	t.Parallel()

	s := styles.CharmtonePantera()
	com := &common.Common{Styles: &s}
	p := NewPermissions(com, permission.PermissionRequest{
		ID: "perm-test", ToolCallID: "tool-call-test", ToolName: "custom_tool",
	})
	area := image.Rect(0, 0, 44, 24)
	screen := uv.NewScreenBuffer(area.Dx(), area.Dy())
	p.Draw(screen, area)

	require.Len(t, p.buttonHits, len(permissionOptions))
	require.Greater(t, p.buttonHits[1].Min.Y, p.buttonHits[0].Min.Y,
		"a 44-column dialog must stack the buttons")
	require.Greater(t, p.buttonHits[2].Min.Y, p.buttonHits[1].Min.Y)

	rows := strings.Split(screen.Render(), "\n")
	for i, rect := range p.buttonHits {
		require.Contains(t, cellText(t, rows[rect.Min.Y], rect.Min.X, rect.Dx()), permissionOptions[i].text)
	}
}
