package model

import (
	"fmt"
	"math/rand"
	"strings"
	"testing"

	uv "github.com/charmbracelet/ultraviolet"
)

func cellsOf(buf uv.ScreenBuffer) []string {
	var out []string
	for y := range buf.Height() {
		var sb strings.Builder
		for x := range buf.Width() {
			c := buf.CellAt(x, y)
			switch {
			case c == nil:
				sb.WriteString("∅")
			case c.Content == "":
				sb.WriteString("''")
			default:
				sb.WriteString(c.Content)
			}
			sb.WriteString(fmt.Sprintf("<%d>", c.Width))
		}
		out = append(out, sb.String())
	}
	return out
}

// TestStyledBlitMatchesDirectDraw compares the cached blit against drawing the
// same string straight into a blank screen, across text changes and shapes.
func TestStyledBlitMatchesDirectDraw(t *testing.T) {
	rng := rand.New(rand.NewSource(7))
	alphabet := []string{"a", "b", "╱", "│", "─", " ", "中", "🙂", "\x1b[31mred\x1b[0m", "\x1b[1mbold\x1b[0m"}
	texts := []string{""}
	for range 3 {
		var lines []string
		for range 1 + rng.Intn(5) {
			var sb strings.Builder
			for range rng.Intn(12) {
				sb.WriteString(alphabet[rng.Intn(len(alphabet))])
			}
			lines = append(lines, sb.String())
		}
		texts = append(texts, strings.Join(lines, "\n"))
	}

	const sw, sh = 60, 12
	areas := []uv.Rectangle{
		uv.Rect(0, 0, 60, 12),
		uv.Rect(2, 1, 40, 6),
		uv.Rect(0, 0, 10, 3),
		uv.Rect(5, 4, 20, 8),
	}

	var blit styledBlit
	for step := range 60 {
		text := texts[rng.Intn(len(texts))]
		area := areas[rng.Intn(len(areas))]

		want := uv.NewScreenBuffer(sw, sh)
		uv.NewStyledString(text).Draw(want, area)

		got := uv.NewScreenBuffer(sw, sh)
		blit.draw(got, area, text)

		if a, b := cellsOf(want), cellsOf(got); !equalStrings(a, b) {
			for y := range a {
				if a[y] != b[y] {
					t.Fatalf("step %d text=%q area=%v\nrow %d\nwant %s\ngot  %s", step, text, area, y, a[y], b[y])
				}
			}
		}
	}
}

func equalStrings(a, b []string) bool {
	if len(a) != len(b) {
		return false
	}
	for i := range a {
		if a[i] != b[i] {
			return false
		}
	}
	return true
}

// TestStyledBlitShrinkAcrossDraws covers the cache path: draw a tall/wide text,
// then a smaller one into the same area.
func TestStyledBlitShrinkAcrossDraws(t *testing.T) {
	var blit styledBlit
	area := uv.Rect(1, 1, 30, 6)
	big := strings.Repeat("wide line here\n", 5) + "tail"
	small := "tiny"

	dst := uv.NewScreenBuffer(40, 10)
	blit.draw(dst, area, big)

	dst2 := uv.NewScreenBuffer(40, 10)
	blit.draw(dst2, area, small)

	want := uv.NewScreenBuffer(40, 10)
	uv.NewStyledString(small).Draw(want, area)
	if a, b := cellsOf(want), cellsOf(dst2); !equalStrings(a, b) {
		for y := range a {
			if a[y] != b[y] {
				t.Fatalf("row %d\nwant %s\ngot  %s", y, a[y], b[y])
			}
		}
	}
}
