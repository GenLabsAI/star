package logo

import (
	"strings"
	"testing"

	"github.com/charmbracelet/crush/internal/ui/styles"
	"github.com/charmbracelet/x/ansi"
	"github.com/stretchr/testify/require"
)

func TestRender(t *testing.T) {
	// Use the default styles to test the rendering function
	s := styles.CharmtonePantera()
	o := Opts{
		FieldColor:   s.Logo.FieldColor,
		TitleColorA:  s.Logo.TitleColorA,
		TitleColorB:  s.Logo.TitleColorB,
		CharmColor:   s.Logo.CharmColor,
		VersionColor: s.Logo.VersionColor,
		Width:        120,
	}

	starRows := []string{
		"▄▀▀▀▀ ▀▀▀▀▀ ▄▀▀▀▄ █▀▀▀▄",
		"▀▀▀▀█   █   █▀▀▀█ █▀▀▀▄",
		"▀▀▀▀▀   ▀   ▀   ▀ ▀   ▀",
	}
	requireStar := func(t *testing.T, rendered string) {
		t.Helper()
		for _, row := range starRows {
			require.Contains(t, rendered, row)
		}
	}

	// Normal render (not hyper, wide)
	logo := ansi.Strip(Render(s.Logo.GradCanvas, "v1.2.3", false, o))
	require.Contains(t, logo, "v1.2.3")
	requireStar(t, logo)
	require.NotContains(t, logo, "╭──╮╶") // the old garbled box-drawing mark is gone
	require.NotContains(t, logo, "█▀▀▀▀") // ensure Hyper (E) logo is absent

	// Hyper render (wide)
	o.Hyper = true
	logoHyper := ansi.Strip(Render(s.Logo.GradCanvas, "v1.2.3", false, o))
	requireStar(t, logoHyper)
	require.Contains(t, logoHyper, "█▀▀▀▀") // Hyper (H, Y, P, E, R) should be present

	// Hyper render (compact)
	logoHyperCompact := ansi.Strip(Render(s.Logo.GradCanvas, "v1.2.3", true, o))
	requireStar(t, logoHyperCompact)
	require.Contains(t, logoHyperCompact, "█▀▀▀▀")
}

func TestSmallRender(t *testing.T) {
	s := styles.CharmtonePantera()
	o := Opts{
		Hyper: false,
	}
	small := ansi.Strip(SmallRender(&s, 20, o))
	require.Contains(t, small, "Star")
	require.NotContains(t, small, "HYPERSTAR")

	o.Hyper = true
	smallHyper := ansi.Strip(SmallRender(&s, 30, o))
	require.Contains(t, smallHyper, "HYPERSTAR")
}

func TestSunburstMark(t *testing.T) {
	mark := ansi.Strip(Sunburst())
	rows := []string{
		"   ▄▄ ▄▄   ",
		"▄█▀▀ ▀ ▀▀█▄",
		"▀██▄ ▄ ▄▄█▀",
		"   ▀▀ ▀▀   ",
	}
	require.Equal(t, rows, strings.Split(mark, "\n"))
	require.Equal(t, 11, sunburstWidth())

	s := styles.CharmtonePantera()
	o := Opts{
		FieldColor:   s.Logo.FieldColor,
		TitleColorA:  s.Logo.TitleColorA,
		TitleColorB:  s.Logo.TitleColorB,
		CharmColor:   s.Logo.CharmColor,
		VersionColor: s.Logo.VersionColor,
		Width:        40,
	}
	// At 40 columns the compact logo keeps the mark and the wordmark whole.
	compact := ansi.Strip(Render(s.Logo.GradCanvas, "v1.2.3", true, o))
	require.Contains(t, compact, rows[1])
	require.Contains(t, compact, "▄▀▀▀▀ ▀▀▀▀▀ ▄▀▀▀▄ █▀▀▀▄")
	for _, line := range strings.Split(compact, "\n") {
		require.LessOrEqual(t, ansi.StringWidth(line), 40)
	}
}
