package model

import (
	"strings"
	"testing"

	tea "charm.land/bubbletea/v2"
	"github.com/charmbracelet/crush/internal/agent/tools"
	"github.com/charmbracelet/crush/internal/config"
	"github.com/charmbracelet/crush/internal/permission"
	"github.com/charmbracelet/crush/internal/ui/dialog"
	"github.com/charmbracelet/x/ansi"
	"github.com/stretchr/testify/require"
)

// permissionRecordingWorkspace records the answers the UI sends back so a
// test can assert that a click resolved the request.
type permissionRecordingWorkspace struct {
	*testWorkspace
	granted []permission.PermissionRequest
	denied  []permission.PermissionRequest
}

func (w *permissionRecordingWorkspace) PermissionGrant(perm permission.PermissionRequest) bool {
	w.granted = append(w.granted, perm)
	return true
}

func (w *permissionRecordingWorkspace) PermissionGrantPersistent(perm permission.PermissionRequest) bool {
	w.granted = append(w.granted, perm)
	return true
}

func (w *permissionRecordingWorkspace) PermissionDeny(perm permission.PermissionRequest) bool {
	w.denied = append(w.denied, perm)
	return true
}

// locateText returns the screen cell where label starts in a rendered frame.
func locateText(t *testing.T, frame, label string) (x, y int) {
	t.Helper()
	for row, line := range strings.Split(frame, "\n") {
		plain := ansi.Strip(line)
		if idx := strings.Index(plain, label); idx >= 0 {
			return ansi.StringWidth(plain[:idx]), row
		}
	}
	t.Fatalf("label %q not found in frame", label)
	return 0, 0
}

// TestMouseClickAnswersPermissionDialog drives a permission prompt through
// the UI's mouse path: clicking a button must resolve the request and close
// the dialog, not just return an action the UI drops. Diff prompts are
// covered too because they skip hover updates while keeping clicks.
func TestMouseClickAnswersPermissionDialog(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name   string
		tool   string
		params string
		hover  bool
	}{
		{
			name:  "plain prompt",
			tool:  "custom_tool",
			hover: true,
		},
		{
			name:   "diff prompt",
			tool:   tools.EditToolName,
			params: `{"file_path":"main.go","old_content":"package main\n","new_content":"package main\n\nfunc main() {}\n"}`,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			ws := &permissionRecordingWorkspace{testWorkspace: &testWorkspace{
				cfg: &config.Config{Options: &config.Options{}},
			}}
			u := newFrameTestUI(t)
			u.com.Workspace = ws

			perm := permission.PermissionRequest{
				ID:         "perm-1",
				ToolCallID: "tool-call-1",
				ToolName:   tt.tool,
				Params:     tt.params,
			}
			u.dialog.OpenDialog(dialog.NewPermissions(u.com, perm))
			u.updateLayoutAndSize()
			require.True(t, u.dialog.ContainsDialog(dialog.PermissionsID))
			require.Equal(t, tt.hover, u.dialog.HandlesHover())

			x, y := locateText(t, u.View().Content, "Deny")
			_, cmd := u.Update(tea.MouseClickMsg{Button: tea.MouseLeft, X: x, Y: y})
			runCmdSync(cmd)

			require.False(t, u.dialog.ContainsDialog(dialog.PermissionsID),
				"clicking Deny must close the permission dialog")
			require.Len(t, ws.denied, 1, "clicking Deny must resolve the request")
			require.Equal(t, "perm-1", ws.denied[0].ID)
			require.Empty(t, ws.granted)
		})
	}
}
