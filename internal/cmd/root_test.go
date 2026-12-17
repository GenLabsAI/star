package cmd

import (
	"bytes"
	"context"
	"io"
	"strings"
	"testing"
	"time"

	"github.com/charmbracelet/crush/internal/proto"
	"github.com/spf13/cobra"
	"github.com/stretchr/testify/require"
)

func TestHasTerminal(t *testing.T) {
	t.Parallel()

	const stdin, stdout uintptr = 0, 1
	tests := []struct {
		name      string
		terminals map[uintptr]bool
		want      bool
	}{
		{"both terminals", map[uintptr]bool{stdin: true, stdout: true}, true},
		{"piped stdin", map[uintptr]bool{stdout: true}, true},
		{"redirected stdout", map[uintptr]bool{stdin: true}, true},
		{"no terminal", map[uintptr]bool{}, false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			isTerminal := func(fd uintptr) bool { return tt.terminals[fd] }
			require.Equal(t, tt.want, hasTerminal(isTerminal, stdin, stdout))
		})
	}
}

// TestWarnPermissionMode covers the permission mode warnings in client/server
// mode, where a project the server already has open keeps its mode: -yy must
// not claim sysadmin mode it did not get, and a project an earlier client
// left in sysadmin mode must not run that way without a word.
// TestWarnRemovedModeFlags covers item 5 of issue #72: a flag for a removed
// mode says plainly that the mode is gone and names what to use instead. It
// must not be silent, and it must not stop the run.
func TestWarnRemovedModeFlags(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name       string
		args       []string
		wantYolo   bool
		wantNormal bool
	}{
		{"nothing", nil, false, false},
		{"-y", []string{"-y"}, true, false},
		{"--yolo", []string{"--yolo"}, true, false},
		{"--normal", []string{"--normal"}, false, true},
		{"-yy still selects sysadmin", []string{"-yy"}, false, false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			cmd := &cobra.Command{Use: "star"}
			cmd.Flags().CountP("yolo", "y", "")
			cmd.Flags().Bool("normal", false, "")
			var out bytes.Buffer
			cmd.SetErr(&out)
			require.NoError(t, cmd.ParseFlags(tt.args))

			warnRemovedModeFlags(cmd)

			require.Equal(t, tt.wantYolo, strings.Contains(out.String(), "yolo mode is gone"), out.String())
			require.Equal(t, tt.wantNormal, strings.Contains(out.String(), "normal mode is gone"), out.String())
			if tt.wantYolo || tt.wantNormal {
				require.Contains(t, out.String(), "never asks for permission",
					"the warning must say what happens instead")
			}
		})
	}
}

func TestWarnPermissionMode(t *testing.T) {
	t.Parallel()

	const (
		plan     = proto.WorkspacePermissionModePlan
		yeehaw   = proto.WorkspacePermissionModeYeehaw
		sysadmin = proto.WorkspacePermissionModeSysadmin
	)
	tests := []struct {
		name              string
		requested, actual proto.WorkspacePermissionMode
		wantKept          bool
		wantSysadmin      bool
	}{
		{"plain", "", "", false, false},
		{"plan", plan, plan, false, false},
		{"sysadmin granted", sysadmin, sysadmin, false, true},
		{"sysadmin left by another client", yeehaw, sysadmin, true, true},
		{"sysadmin asked of a plan project", sysadmin, plan, true, false},
		{"yeehaw asked of a plan project", yeehaw, plan, true, false},
		{"default mode is sysadmin", "", sysadmin, false, true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			var out bytes.Buffer
			warnPermissionMode(&out, tt.requested, tt.actual)
			require.Equal(t, tt.wantKept, bytes.Contains(out.Bytes(), []byte("already open on the server")), out.String())
			require.Equal(t, tt.wantSysadmin, bytes.Contains(out.Bytes(), []byte(sysadminModeWarning)), out.String())
		})
	}
}

func TestReadAllContext(t *testing.T) {
	t.Parallel()

	t.Run("reads until EOF", func(t *testing.T) {
		t.Parallel()
		bts, err := readAllContext(t.Context(), strings.NewReader("hello"))
		require.NoError(t, err)
		require.Equal(t, "hello", string(bts))
	})

	t.Run("stops when the context is done", func(t *testing.T) {
		t.Parallel()
		pr, pw := io.Pipe()
		t.Cleanup(func() { _ = pw.Close() })

		ctx, cancel := context.WithCancel(t.Context())
		time.AfterFunc(10*time.Millisecond, cancel)

		_, err := readAllContext(ctx, pr)
		require.ErrorIs(t, err, context.Canceled)
	})
}
