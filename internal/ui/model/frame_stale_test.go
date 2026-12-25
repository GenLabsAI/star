package model

import (
	"strings"
	"testing"

	tea "charm.land/bubbletea/v2"
	uv "github.com/charmbracelet/ultraviolet"
	"github.com/stretchr/testify/require"
)

// drawRows paints the given rows at the top of the frame area. It writes over
// whatever the area holds, exactly like the real draw callbacks do: a frame
// starts from a blank canvas, so a row with no text is blank.
func drawRows(rows ...string) func(uv.Screen, uv.Rectangle) *tea.Cursor {
	return func(scr uv.Screen, area uv.Rectangle) *tea.Cursor {
		uv.NewStyledString(strings.Join(rows, "\n")).Draw(scr, area)
		return nil
	}
}

// A tool panel is drawn over rows the transcript used behind it. The frame
// after the panel appears must not carry any of the transcript's cells: the
// terminal only rewrites what the frame reports as changed, so a leftover row
// in the frame is a leftover row on the screen until something else repaints
// it. This is the "older lines show through the panel" and "Saved. drawn over
// the panel's corner" class of glitch.
func TestFrameRendererDropsRowsTheNewFrameDoesNotPaint(t *testing.T) {
	t.Parallel()

	var f frameRenderer
	transcript, _ := f.frame(28, 6, false, drawRows(
		"transcript row one",
		"transcript row two",
		"",
		"Saved. Here's the plan",
	), nil)
	require.Contains(t, transcript, "transcript row two")
	require.Contains(t, transcript, "Saved. Here's the plan")

	panel, _ := f.frame(28, 6, false, drawRows("   1   # the plan"), nil)
	require.NotContains(t, panel, "transcript", "the transcript stayed inside the panel")
	require.NotContains(t, panel, "Saved.", "the transcript's last row survived under the panel")
	require.Contains(t, panel, "# the plan")
	require.Equal(t, 6, strings.Count(panel, "\n")+1, "the frame keeps the screen height")
}

// A row that gets shorter must not keep its old tail, which is the "two or
// three rows come back shifted left" glitch: the old tail is drawn where the
// new row has nothing.
func TestFrameRendererTrimsAShortenedRow(t *testing.T) {
	t.Parallel()

	var f frameRenderer
	_, _ = f.frame(20, 3, false, drawRows("  a long transcript row"), nil)

	short, _ := f.frame(20, 3, false, drawRows("  ab"), nil)
	rows := strings.Split(short, "\n")
	require.Equal(t, 3, len(rows))
	require.Equal(t, "  ab", rows[0], "the shortened row kept its old tail")
}

// A source build reports its version as "devel". The wordmark replaced the
// first "v" with a separator space, which printed "de" plus " el" in the
// middle of the STAR wordmark on every frame of a development build.
func TestLogoVersionText(t *testing.T) {
	t.Parallel()

	require.Equal(t, " devel", logoVersionText("devel"))
	require.Equal(t, " 1.0.0", logoVersionText("v1.0.0"))
	require.Equal(t, " 1.0.0", logoVersionText("1.0.0"))
}
