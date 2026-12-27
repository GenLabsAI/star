package dialog

import (
	"image"
	"image/color"
	"testing"

	uv "github.com/charmbracelet/ultraviolet"
	"github.com/stretchr/testify/require"
)

// TestDialogCellsGetAnOpaqueBackground guards the dialog backdrop. Nested
// styles (title gradients, inputs, selected rows) reset the background in
// their ANSI runs, which used to leave those cells transparent so the
// terminal wallpaper or old screen text showed through the dialog.
func TestDialogCellsGetAnOpaqueBackground(t *testing.T) {
	t.Parallel()

	scr := uv.NewScreenBuffer(12, 3)
	area := scr.Bounds()
	bg := color.RGBA{R: 16, G: 16, B: 20, A: 255}
	selection := color.RGBA{R: 62, G: 62, B: 200, A: 255}
	view := "\x1b[38;5;63m│\x1b[48;5;235m title \x1b[49mplain\x1b[0m\n" +
		"\x1b[48;2;62;62;200m selected \x1b[49mrest\n" +
		"tail"

	DrawCenterCursor(scr, area, view, nil, bg)

	box := image.Rect(0, 0, 12, 3)
	for y := box.Min.Y; y < box.Max.Y; y++ {
		for x := box.Min.X; x < box.Max.X; x++ {
			cell := scr.CellAt(x, y)
			require.NotNil(t, cell.Style.Bg, "cell (%d,%d) must have a background", x, y)
		}
	}
	require.Equal(t, selection, scr.CellAt(0, 1).Style.Bg, "explicit backgrounds must stay")
	require.Equal(t, bg, scr.CellAt(10, 0).Style.Bg, "reset cells get the dialog background")

	// A nil background (onboarding, no frame) leaves cells transparent.
	scr2 := uv.NewScreenBuffer(4, 1)
	DrawCenterCursor(scr2, scr2.Bounds(), "text", nil, nil)
	require.Nil(t, scr2.CellAt(0, 0).Style.Bg)
}
