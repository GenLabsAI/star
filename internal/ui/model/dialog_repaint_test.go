package model

import (
	"image"
	"testing"

	tea "charm.land/bubbletea/v2"
	"github.com/charmbracelet/crush/internal/ui/dialog"
	uv "github.com/charmbracelet/ultraviolet"
	"github.com/stretchr/testify/require"
)

// ghostTextDialog paints a sentinel string at a fixed screen position so a
// test can prove the canvas is reset when the dialog closes.
type ghostTextDialog struct {
	text string
	at   image.Point
}

func (ghostTextDialog) ID() string                      { return "ghost-text" }
func (ghostTextDialog) HandleMsg(tea.Msg) dialog.Action { return nil }
func (d ghostTextDialog) Draw(scr uv.Screen, _ uv.Rectangle) *tea.Cursor {
	uv.NewStyledString(d.text).Draw(scr, image.Rect(d.at.X, d.at.Y, d.at.X+len(d.text), d.at.Y+1))
	return nil
}

func TestDialogCloseClearsPaintedCells(t *testing.T) {
	t.Parallel()

	u := newFrameTestUI(t)
	// Keep the wide layout: the compact header is not part of this fixture.
	u.width, u.height = 140, 45
	u.updateLayoutAndSize()
	u.chat.ScrollToTop()

	// Paint over a blank part of a chat row. The cached chat buffer has no
	// cells there, so only an explicit clear can remove the dialog text.
	const text = "MODAL_GHOST"
	at := image.Pt(u.layout.main.Min.X+8, u.layout.main.Min.Y+4)
	u.dialog.OpenDialog(ghostTextDialog{text: text, at: at})

	require.Contains(t, u.View().Content, text)

	u.dialog.CloseFrontDialog()
	require.NotContains(t, u.View().Content, text,
		"closing a dialog must clear cells it painted over blank chat rows")
}

// TestFrameComposeBufferIsBlanked proves the compose canvas starts blank on
// every frame. Anything painted into it by an overlay (a popup, a dialog, the
// fork button) must be gone on the next frame even when the components under
// it redraw byte-identical content and are never told to invalidate: that
// manual bookkeeping is what left ghost cells behind before.
func TestFrameComposeBufferIsBlanked(t *testing.T) {
	t.Parallel()

	u := newFrameTestUI(t)
	u.width, u.height = 120, 40
	u.updateLayoutAndSize()
	want := u.View().Content

	// Paint junk over the middle of the screen the way a popup does, then
	// leave it there without invalidating anything.
	canvas := u.frameCanvas()
	uv.NewStyledString("POPUP_GHOST").Draw(canvas, image.Rect(10, 10, 21, 11))
	require.Contains(t, canvas.Render(), "POPUP_GHOST")

	require.Equal(t, want, u.View().Content,
		"a frame must never inherit cells painted by an overlay")
}

// repaintTestMsg changes nothing by itself; it is the update that carries a
// dialog transition.
type repaintTestMsg struct{}

// A modal is the largest change a single frame makes, and the cells it covers
// and uncovers are exactly where a stale terminal buffer shows through, so the
// heal must happen with the transition rather than on the next timer tick.
func TestDialogChangesAskForFullRepaint(t *testing.T) {
	t.Parallel()

	u := newFrameTestUI(t)
	u.width, u.height = 120, 40
	u.updateLayoutAndSize()

	u.dialog.OpenDialog(stubDialog{})
	_, cmd := u.Update(repaintTestMsg{})
	require.True(t, hasMessage(cmd, tea.ClearScreen()),
		"opening a dialog must erase the cells it is about to cover")

	u.dialog.CloseFrontDialog()
	_, cmd = u.Update(repaintTestMsg{})
	require.True(t, hasMessage(cmd, tea.ClearScreen()),
		"closing a dialog must erase the cells it leaves behind")

	_, cmd = u.Update(repaintTestMsg{})
	require.False(t, hasMessage(cmd, tea.ClearScreen()),
		"an update that leaves the dialog layer alone must not repaint")
}

// A palette that closes as another dialog opens in the same update leaves the
// dialog layer non-empty, so only the identity of the front dialog can see
// that the rows the first one occupied have to be redrawn.
func TestDialogSwapAsksForFullRepaint(t *testing.T) {
	t.Parallel()

	u := newFrameTestUI(t)
	u.width, u.height = 120, 40
	u.updateLayoutAndSize()

	u.dialog.OpenDialog(stubDialog{})
	_, cmd := u.Update(repaintTestMsg{})
	require.True(t, hasMessage(cmd, tea.ClearScreen()))

	u.dialog.CloseFrontDialog()
	u.dialog.OpenDialog(ghostTextDialog{text: "swap", at: image.Pt(1, 1)})
	_, cmd = u.Update(repaintTestMsg{})
	require.True(t, hasMessage(cmd, tea.ClearScreen()),
		"replacing one dialog with another must erase the rows it vacated")
}
