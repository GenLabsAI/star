package common

// Copying nothing is not copying: an empty write empties the clipboard, and a
// terminal treats an empty OSC 52 payload as a reset. A blank selection must
// leave the clipboard alone and say so instead.
//
// A copy that cannot be confirmed must leave the text somewhere the user can
// reach, and say where, once per session.
//
// Run with:
//
//	go test ./internal/ui/common -run TestCopy -count=1 -v

import (
	"errors"
	"os"
	"reflect"
	"testing"

	tea "charm.land/bubbletea/v2"
	"github.com/charmbracelet/crush/internal/clipboard"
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
	// The guard trims only to decide, never to change what is copied.
	var written string
	stubClipboard(t, func(text string) error {
		written = text
		return nil
	})
	info := copyReportedMessage(t, "  indented line\n\nsecond", "Copied")
	require.Equal(t, "  indented line\n\nsecond", written)
	require.Equal(t, "Copied", info.Msg)
	require.Equal(t, util.InfoTypeInfo, info.Type)
}

// A machine with no system clipboard is the case Star sees over SSH: the text
// goes to the terminal, and a copy that cannot be checked must leave a file
// behind and name it.
func TestCopySavesSpareCopyWhenClipboardIsMissing(t *testing.T) {
	stubClipboard(t, func(string) error { return clipboard.ErrUnsupported })
	stubSpareFile(t, "/tmp/star-copy-1.txt")
	resetCopyFallbackNotice()
	t.Cleanup(resetCopyFallbackNotice)

	outcome, path := copyText("hello")
	require.Equal(t, copyUnconfirmed, outcome)
	require.Equal(t, "/tmp/star-copy-1.txt", path)

	info := copyReportedMessage(t, "hello", "Copied")
	require.Equal(t, util.InfoTypeWarn, info.Type, "an unconfirmed copy must not claim plain success")
	require.Contains(t, info.Msg, path, "the line must say where the text went")
}

func TestCopySavesSpareCopyWhenTheWriteDoesNotLand(t *testing.T) {
	stubClipboard(t, func(string) error { return clipboard.ErrWriteFailed })
	stubSpareFile(t, "/tmp/star-copy-2.txt")

	outcome, path := copyText("hello")
	require.Equal(t, copyUnconfirmed, outcome)
	require.Equal(t, "/tmp/star-copy-2.txt", path)
}

// The fallback file is the real thing: it must hold the copied text.
func TestCopySpareFileHoldsTheText(t *testing.T) {
	text := "one line\n  and an indented one\n"
	path, err := saveCopyToTempFile(text)
	require.NoError(t, err)
	t.Cleanup(func() { os.Remove(path) })

	got, err := os.ReadFile(path)
	require.NoError(t, err)
	require.Equal(t, text, string(got))
}

// The user is told once where spare copies go, not on every copy.
func TestCopyFallbackNoticeIsShownOnce(t *testing.T) {
	stubClipboard(t, func(string) error { return clipboard.ErrUnsupported })
	stubSpareFile(t, "/tmp/star-copy-3.txt")
	resetCopyFallbackNotice()
	t.Cleanup(resetCopyFallbackNotice)

	first := copyReportedMessage(t, "hello", "Copied")
	require.Equal(t, util.InfoTypeWarn, first.Type)
	require.Contains(t, first.Msg, "/tmp/star-copy-3.txt")

	second := copyReportedMessage(t, "again", "Copied")
	require.Equal(t, "Copied", second.Msg, "the fallback line must not repeat")
	require.Equal(t, util.InfoTypeInfo, second.Type)
}

// Nothing to fall back to: say the copy failed instead of naming a file that
// does not exist.
func TestCopyReportsFailureWhenTheSpareCopyCannotBeSaved(t *testing.T) {
	stubClipboard(t, func(string) error { return clipboard.ErrWriteFailed })
	saveCopyFile = func(string) (string, error) { return "", errors.New("disk full") }
	t.Cleanup(func() { saveCopyFile = saveCopyToTempFile })

	outcome, path := copyText("hello")
	require.Equal(t, copyFailed, outcome)
	require.Empty(t, path)

	info := copyReportedMessage(t, "hello", "Copied")
	require.Equal(t, util.InfoTypeWarn, info.Type)
	require.Contains(t, info.Msg, "Failed to copy")
}

func stubClipboard(t *testing.T, write func(string) error) {
	t.Helper()
	old := writeNativeClipboard
	writeNativeClipboard = write
	t.Cleanup(func() { writeNativeClipboard = old })
}

func stubSpareFile(t *testing.T, path string) {
	t.Helper()
	saveCopyFile = func(string) (string, error) { return path, nil }
	t.Cleanup(func() { saveCopyFile = saveCopyToTempFile })
}

// copyReportedMessage runs a copy and returns the info message it reports. A
// copy returns a sequence of commands, and the report is the last of them, so
// only that one is run here: sending the terminal copy would write to the test
// output.
func copyReportedMessage(t *testing.T, text, successMessage string) util.InfoMsg {
	t.Helper()
	msg := CopyToClipboardWithCallback(text, successMessage, nil)()

	if info, ok := msg.(util.InfoMsg); ok {
		return info
	}
	v := reflect.ValueOf(msg)
	require.Equal(t, reflect.Slice, v.Kind(), "a copy must report through a sequence, got %T", msg)
	require.Positive(t, v.Len())
	last, ok := v.Index(v.Len() - 1).Interface().(tea.Cmd)
	require.True(t, ok)
	info, ok := last().(util.InfoMsg)
	require.True(t, ok, "the last command of a copy must report to the user")
	return info
}
