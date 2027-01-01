// Package logo renders the Star wordmark in a stylized way.
package logo

import (
	"fmt"
	"image/color"
	"math/rand/v2"
	"strings"

	"charm.land/lipgloss/v2"
	"github.com/charmbracelet/crush/internal/ui/styles"
	"github.com/charmbracelet/x/ansi"
)

// letterform represents a letterform. It can be stretched horizontally by
// a given amount via the boolean argument.
type letterform func(bool) string

const diag = `╱`

// Opts are the options for rendering the Crush title art.
type Opts struct {
	FieldColor   color.Color // diagonal lines
	TitleColorA  color.Color // left gradient ramp point
	TitleColorB  color.Color // right gradient ramp point
	CharmColor   color.Color // Charm™ text color
	VersionColor color.Color // version text color
	Width        int         // width of the rendered logo, used for truncation
	Hyper        bool        // whether it is Crush or Hypercrush

	// When true, stretch a random letterform on each render. Has no effect in
	// compact mode. Mainly for testing. In production you will want to cache
	// the stretched letterform to keep the logo from jittering on resize.
	Unstable bool
}

// Render renders the Star logo. Set the argument to true to render the narrow
// version, intended for use in a sidebar.
//
// The compact argument determines whether it renders compact for the sidebar
// or wider for the main pane. The sunburst mark sits beside the STAR wordmark
// in both forms; on terminals too narrow for both, the wordmark stays whole
// and the mark is dropped.
func Render(base lipgloss.Style, version string, compact bool, o Opts) string {
	fg := func(c color.Color, s string) string {
		return lipgloss.NewStyle().Foreground(c).Render(s)
	}

	// Title.
	var title string
	if o.Hyper {
		const spacing = 1
		hyperLetterforms := []letterform{
			LetterH,
			LetterYAlt,
			LetterP,
			LetterE,
			LetterR,
		}
		stretchIndex := -1
		if !compact && !o.Unstable {
			stretchIndex = cachedRandN(len(hyperLetterforms))
		} else if !compact && o.Unstable {
			stretchIndex = rand.IntN(len(hyperLetterforms))
		}
		hyperWord := renderWord(spacing, stretchIndex, hyperLetterforms...)
		if compact {
			title = hyperWord + "\n" + renderStarWordmark()
		} else {
			title = lipgloss.JoinHorizontal(lipgloss.Top, hyperWord, "  ", renderStarWordmark())
		}
	} else {
		title = renderStarWordmark()
	}
	titleWidth := lipgloss.Width(title)
	b := new(strings.Builder)
	for r := range strings.SplitSeq(title, "\n") {
		fmt.Fprintln(b, styles.ApplyForegroundGrad(base, r, o.TitleColorA, o.TitleColorB))
	}
	title = b.String()

	// Diagonals and version.
	metaRowGap := 1
	maxVersionWidth := titleWidth - metaRowGap
	version = ansi.Truncate(version, maxVersionWidth, "…")
	if o.Hyper && compact {
		version += " "
	}

	metaRow := fg(o.VersionColor, version)
	if !compact {
		leftDiagonalsWidth := max(0, titleWidth-lipgloss.Width(version)-metaRowGap)
		metaRow = fg(o.FieldColor, strings.Repeat(diag, leftDiagonalsWidth)) + fg(o.FieldColor, strings.Repeat(diag, metaRowGap)) + metaRow
	}

	// Join the meta row and the big title. The sunburst mark sits to the left
	// of the wordmark, inside the same rows the header already reserves.
	wordmark := strings.TrimSpace(metaRow + "\n" + title)
	mark := Sunburst()
	art := lipgloss.JoinHorizontal(lipgloss.Top, mark, "  ", wordmark)
	artWidth := lipgloss.Width(art)

	// Narrow version. If this is Hyperstar, this is also a stacked version.
	if compact {
		// Keep the rows whole: when the mark and the wordmark do not both
		// fit, fall back to the wordmark alone so a caller can shrink again
		// instead of showing half a letter or half a mark.
		if o.Width > 0 && artWidth > o.Width {
			return wordmark
		}
		return art
	}

	fieldHeight := lipgloss.Height(art)

	// Left field.
	const leftWidth = 6
	leftFieldRow := fg(o.FieldColor, strings.Repeat(diag, leftWidth))
	leftField := new(strings.Builder)
	for range fieldHeight {
		fmt.Fprintln(leftField, leftFieldRow)
	}

	// Right field.
	rightWidth := max(15, o.Width-artWidth-leftWidth-2) // 2 for the gap.
	const stepDownAt = 0
	rightField := new(strings.Builder)
	for i := range fieldHeight {
		width := rightWidth
		if i >= stepDownAt {
			width = max(0, rightWidth-(i-stepDownAt))
		}
		fmt.Fprint(rightField, fg(o.FieldColor, strings.Repeat(diag, width)), "\n")
	}

	// Return the wide version.
	const hGap = " "
	logo := lipgloss.JoinHorizontal(lipgloss.Top, leftField.String(), hGap, art, hGap, rightField.String())
	if o.Width > 0 {
		// Truncate the logo to the specified width.
		lines := strings.Split(logo, "\n")
		for i, line := range lines {
			lines[i] = ansi.Truncate(line, o.Width, "")
		}
		logo = strings.Join(lines, "\n")
	}
	return logo
}

// SmallRender renders a smaller version of the Star logo, suitable for
// smaller windows or sidebar usage.
func SmallRender(t *styles.Styles, width int, o Opts) string {
	name := "Star"
	if o.Hyper {
		name = "HYPERSTAR"
	}
	// Use diagonals instead of Charm™
	diags := t.Logo.SmallDiagonals.Render("╱╱╱")
	title := fmt.Sprintf("%s %s", diags, styles.ApplyBoldForegroundGrad(t.Logo.GradCanvas, name, t.Logo.SmallGradFromColor, t.Logo.SmallGradToColor))
	remainingWidth := width - lipgloss.Width(title) - 1 // 1 for the space after the name
	if remainingWidth > 0 {
		lines := strings.Repeat("╱", remainingWidth)
		title = fmt.Sprintf("%s %s", title, t.Logo.SmallDiagonals.Render(lines))
	}
	return title
}
