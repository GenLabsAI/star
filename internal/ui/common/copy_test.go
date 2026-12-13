package common

// Copying nothing is not copying: an empty write empties the clipboard, and a
// terminal treats an empty OSC 52 payload as a reset. A blank selection must
// leave the clipboard alone and say so instead.
//
// Run with:
//
//	go test ./internal/ui/common -run TestCopyToClipboardRefusesEmpty -count=1 -v

import (
	"testing"

	"github.com/charmbracelet/crush/internal/ui/util"
	"github.com/stretchr/testify/require"
)

func TestCopyToClipboardRefusesEmpty(t *testing.T) {
	t.Parallel()

	for _, text := range []string{"", "   ", "\n\n\t \n"} {
		msg := CopyToClipboardWithCallback(text, "Copied", nil)()
		info, ok := msg.(util.InfoMsg)
		require.True(t, ok, "an empty copy must report back, not run silently")
		require.Equal(t, util.InfoTypeWarn, info.Type, "an empty copy is a warning")
		require.Contains(t, info.Msg, "Nothing to copy")
	}
}

func TestCopyToClipboardKeepsWhitespaceInRealText(t *testing.T) {
	t.Parallel()

	// The guard trims only to decide, never to change what is copied.
	text := "  indented line\n\nsecond"
	msg := CopyToClipboardWithCallback(text, "Copied", nil)()
	require.NotNil(t, msg)
	if info, ok := msg.(util.InfoMsg); ok {
		require.NotEqual(t, util.InfoTypeWarn, info.Type,
			"real text must take the copy path, not the empty guard")
	}
}
