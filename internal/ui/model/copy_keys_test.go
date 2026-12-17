package model

// The copy keys on a selection: ctrl+c and ctrl+insert must copy the marked
// text and never raise the quit warning. With nothing marked, ctrl+c keeps
// its usual quit path and ctrl+insert never quits at all.
//
// Run with:
//
//	go test ./internal/ui/model -run TestCopyKeys -count=1 -v

import (
	"strings"
	"testing"
	"time"

	tea "charm.land/bubbletea/v2"
	"github.com/charmbracelet/crush/internal/ui/dialog"
	"github.com/stretchr/testify/require"
)

var (
	ctrlC      = tea.KeyPressMsg{Code: 'c', Mod: tea.ModCtrl}
	ctrlInsert = tea.KeyPressMsg{Code: tea.KeyInsert, Mod: tea.ModCtrl}
)

// copyKeysEditorUI returns a UI with "hello" in the editor and the first two
// characters selected, the way shift+right marks them.
func copyKeysEditorUI(t *testing.T) *UI {
	t.Helper()

	u := newSelectionTestUI()
	u.keyMap = DefaultKeyMap()
	for _, r := range "hello" {
		u.textarea.InsertRune(r)
	}
	u.textarea.CursorStart()
	_, _ = u.Update(tea.KeyPressMsg{Code: tea.KeyRight, Mod: tea.ModShift})
	_, _ = u.Update(tea.KeyPressMsg{Code: tea.KeyRight, Mod: tea.ModShift})
	require.True(t, u.textarea.HasSelection())
	return u
}

// copyKeysChatUI returns a UI with a live drag selection over the reply.
func copyKeysChatUI(t *testing.T) *UI {
	t.Helper()

	u := copyFixture(t)
	u.keyMap = DefaultKeyMap()

	row := -1
	for y := 0; y < u.chat.Height(); y++ {
		if strings.Contains(chatRowText(u, y), "Here is the whole answer") {
			row = y
			break
		}
	}
	require.NotEqual(t, -1, row, "the reply text must be on screen")

	handledDown, _ := u.chat.HandleMouseDown(6, row)
	require.True(t, handledDown)
	require.True(t, u.chat.HandleMouseDrag(40, row))
	require.True(t, u.chat.HandleMouseUp(40, row))
	copyDraw(u)
	require.True(t, u.chat.HasHighlight())
	return u
}

// TestCopyKeysCopyASelection covers both keys with text marked: the key copies
// through the usual copy path and the quit warning stays away.
func TestCopyKeysCopyASelection(t *testing.T) {
	t.Parallel()

	keys := []struct {
		name string
		key  tea.KeyPressMsg
	}{
		{"ctrl+c", ctrlC},
		{"ctrl+insert", ctrlInsert},
	}
	for _, tt := range keys {
		t.Run(tt.name+" copies the editor selection", func(t *testing.T) {
			t.Parallel()

			u := copyKeysEditorUI(t)
			cmd := u.handleKeyPressMsg(tt.key)

			require.NotNil(t, cmd, "a copy must report where the text went")
			require.False(t, u.dialog.ContainsDialog(dialog.QuitID),
				"a selection must not raise the quit warning")
			require.Equal(t, "hello", u.textarea.Value(),
				"copying must not remove the text")
		})
		t.Run(tt.name+" copies the chat selection", func(t *testing.T) {
			t.Parallel()

			u := copyKeysChatUI(t)
			cmd := u.handleKeyPressMsg(tt.key)

			require.NotNil(t, cmd, "a copy must report where the text went")
			require.False(t, u.dialog.ContainsDialog(dialog.QuitID),
				"a selection must not raise the quit warning")
			require.NotEmpty(t, u.chat.HighlightContent(),
				"the selection stays until the copy lands")
		})
	}
}

// TestCtrlCWithoutSelectionQuits covers ctrl+c alone: nothing marked means the
// usual quit path, warning included.
func TestCtrlCWithoutSelectionQuits(t *testing.T) {
	t.Parallel()

	u := newSelectionTestUI()
	u.keyMap = DefaultKeyMap()
	require.False(t, u.textarea.HasSelection())
	require.False(t, u.chat.HasHighlight())

	u.handleKeyPressMsg(ctrlC)

	require.True(t, u.dialog.ContainsDialog(dialog.QuitID),
		"ctrl+c with nothing selected must keep its usual quit path")
}

// TestCtrlCWithTerminalFocusedGoesToTheCommand is the one place where ctrl+c
// must copy nothing and quit nothing: a live terminal panel has the keyboard,
// so the key belongs to the command that is running there.
func TestCtrlCWithTerminalFocusedGoesToTheCommand(t *testing.T) {
	needsPOSIXShell(t)

	// The command reports the interrupt through its exit code, so the code
	// says whether the key reached the process.
	u, session := newTerminalUIWithCommand(t, false, "sess-A",
		"sh -c 'trap \"exit 7\" INT; printf attached; while :; do sleep 0.2; done'")
	u.keyMap = DefaultKeyMap()
	require.Equal(t, uiFocusTerminal, u.focus, "a live terminal has the keyboard")

	// A selection waits in the editor. It must not be what ctrl+c acts on.
	// The editor model takes keys only while it is focused, which it is not
	// here, so it is focused just long enough to mark the text.
	u.textarea.SetValue("hello")
	u.textarea.CursorStart()
	u.textarea.Focus()
	u.textarea, _ = u.textarea.Update(tea.KeyPressMsg{Code: tea.KeyRight, Mod: tea.ModShift})
	u.textarea.Blur()
	require.True(t, u.textarea.HasSelection(), "the fixture needs a selection to protect")

	// The dialog ignores keystrokes during its start-up grace period.
	time.Sleep(1700 * time.Millisecond)

	cmd := u.handleKeyPressMsg(ctrlC)
	require.Nil(t, cmd, "ctrl+c in the terminal reports nothing to the UI")
	require.False(t, u.dialog.ContainsDialog(dialog.QuitID),
		"ctrl+c in the terminal must not raise the quit warning")
	require.True(t, u.textarea.HasSelection(),
		"ctrl+c in the terminal must not copy the editor selection")

	select {
	case <-session.Done():
	case <-time.After(15 * time.Second):
		t.Fatal("the running command did not take ctrl+c")
	}
	require.Equal(t, 7, session.ExitCode(), "the command ran its ctrl+c trap")
}

// TestCtrlInsertWithoutSelectionDoesNothing covers ctrl+insert alone: it never
// quits and never copies.
func TestCtrlInsertWithoutSelectionDoesNothing(t *testing.T) {
	t.Parallel()

	u := newSelectionTestUI()
	u.keyMap = DefaultKeyMap()
	require.False(t, u.textarea.HasSelection())
	require.False(t, u.chat.HasHighlight())

	require.Nil(t, u.handleKeyPressMsg(ctrlInsert))
	require.False(t, u.dialog.ContainsDialog(dialog.QuitID),
		"ctrl+insert must never quit")
}
