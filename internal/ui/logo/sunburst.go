package logo

import (
	"strings"

	"charm.land/lipgloss/v2"
)

// SunburstGold is the owner's gold from the Star sunburst logo.
const SunburstGold = "#F5A623"

// sunburstRows is the hand-drawn sunburst ring from the owner's SVG,
// rendered as half blocks at 11 cells wide and 4 rows tall. The middle
// stays open, and the bumps around the ring are the eight points. Four rows
// keep the mark inside the header height the welcome screen already reserves.
var sunburstRows = [...]string{
	"   ▄▄ ▄▄   ",
	"▄█▀▀ ▀ ▀▀█▄",
	"▀██▄ ▄ ▄▄█▀",
	"   ▀▀ ▀▀   ",
}

// Sunburst renders the Star sunburst mark as half-block art. The mark is
// drawn in the owner's gold. Lipgloss drops the colour codes on terminals
// that do not support colour, so the block shape remains as plain text.
func Sunburst() string {
	gold := lipgloss.NewStyle().Foreground(lipgloss.Color(SunburstGold))
	lines := make([]string, len(sunburstRows))
	for i, row := range sunburstRows {
		lines[i] = gold.Render(row)
	}
	return strings.Join(lines, "\n")
}

// sunburstWidth is the cell width of the sunburst mark.
func sunburstWidth() int {
	w := 0
	for _, row := range sunburstRows {
		w = max(w, len([]rune(row)))
	}
	return w
}
