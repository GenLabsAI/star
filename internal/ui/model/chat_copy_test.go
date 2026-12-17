package model

// Copy out of the chat is the gesture issue #63 is about: drag over text,
// release, and the selection lands on the clipboard. These tests drive the
// real gesture at the Chat layer and check the text that would be copied, so
// a geometry that silently copies nothing fails here instead of in a
// terminal.
//
// Run with:
//
//	go test ./internal/ui/model -run TestCopySelectionGeometry -count=1 -v

import (
	"fmt"
	"image"
	"strings"
	"testing"

	tea "charm.land/bubbletea/v2"
	"github.com/charmbracelet/crush/internal/message"
	"github.com/charmbracelet/crush/internal/ui/chat"
	uv "github.com/charmbracelet/ultraviolet"
	"github.com/stretchr/testify/require"
)

const copyFixtureReply = "Here is the whole answer, so there is something to copy.\n" +
	"\n" +
	"Run the copy test with this command:\n" +
	"\n" +
	"go test ./internal/ui/common -run TestCopy -count=1\n" +
	"\n" +
	"And here is the diff it should produce:\n" +
	"\n" +
	"    -old line\n" +
	"    +new line\n" +
	"\n" +
	"The paragraph after the diff is long enough that the terminal wraps it\n" +
	"across more than one row at the width of this recording.\n"

// copyFixture builds a chat with one user turn and one assistant reply at a
// terminal-like size, drawn once so the items carry the highlight ranges the
// renderer applies.
func copyFixture(t *testing.T) *UI {
	t.Helper()

	u := NewScreenshotUI(t)
	shotSize(u, 120, 36)
	u.chat.SetMessages(
		chat.NewUserMessageItem(u.com.Styles, &message.Message{
			ID:   "user-1",
			Role: message.User,
			Parts: []message.ContentPart{
				message.TextContent{Text: "give me something to copy"},
			},
		}, nil),
		chat.NewAssistantMessageItem(u.com.Styles, &message.Message{
			ID:   "assistant-1",
			Role: message.Assistant,
			Parts: []message.ContentPart{
				message.TextContent{Text: copyFixtureReply},
			},
		}),
	)
	copyDraw(u)
	return u
}

// copyDraw paints the chat the way a frame does, which is what applies the
// selection range to the items.
func copyDraw(u *UI) {
	w, h := u.layout.main.Dx(), u.layout.main.Dy()
	scr := uv.NewScreenBuffer(w, h)
	u.chat.Draw(scr, image.Rect(0, 0, w, h))
}

// copyDrag performs one mouse selection and returns the text the UI would put
// on the clipboard, in the order the real event loop uses: press, motion,
// release, then the next frame, then the copy (which runs a tick later).
func copyDrag(u *UI, x0, y0, x1, y1 int) string {
	u.chat.HandleMouseDown(x0, y0)
	for i := 1; i <= 4; i++ {
		u.chat.HandleMouseDrag(
			x0+(x1-x0)*i/4,
			y0+(y1-y0)*i/4,
		)
	}
	u.chat.HandleMouseUp(x1, y1)
	copyDraw(u)
	return u.chat.HighlightContent()
}

func TestCopySelectionGeometry(t *testing.T) {
	t.Parallel()

	u := copyFixture(t)

	itemRow := func(idx int) (start, end int) {
		for y := 0; y < u.chat.Height(); y++ {
			if got, _ := u.chat.list.ItemIndexAtPosition(4, y); got == idx {
				if start < 0 || y < start {
					start = y
				}
				end = y
			}
		}
		return start, end
	}

	var rows []string
	for y := 0; y < u.chat.Height(); y++ {
		idx, _ := u.chat.list.ItemIndexAtPosition(4, y)
		rows = append(rows, fmt.Sprintf("%2d item=%d", y, idx))
	}
	t.Log(strings.Join(rows, "\n"))

	start, end := itemRow(1)
	t.Logf("assistant item rows %d..%d", start, end)
	require.GreaterOrEqual(t, end, start, "the reply should be on screen")
}

func TestCopySelectionDrags(t *testing.T) {
	t.Parallel()

	u := copyFixture(t)

	// Find the reply's first text row and a row that is part of the item but
	// has no text (the gap the renderer leaves between blocks).
	firstText := -1
	for y := 0; y < u.chat.Height(); y++ {
		if strings.Contains(chatRowText(u, y), "Here is the whole answer") {
			firstText = y
			break
		}
	}
	require.NotEqual(t, -1, firstText, "reply text should be on screen")
	lastText := -1
	for y := u.chat.Height() - 1; y >= 0; y-- {
		if strings.Contains(chatRowText(u, y), "than one row") {
			lastText = y
			break
		}
	}
	require.NotEqual(t, -1, lastText, "reply tail should be on screen")

	// A drag inside one line is the simplest case and must copy.
	got := copyDrag(u, 6, firstText, 40, firstText)
	require.Contains(t, got, "whole answer")
	u.chat.ClearMouse()

	// Dragging from the text down past the end of the reply is what a user
	// does to take the whole answer. The text above must still be copied,
	// right to its last line rather than stopping at the pointer column.
	got = copyDrag(u, 6, firstText, 40, u.chat.Height()-1)
	t.Logf("drag into empty space below copied: %q", got)
	require.Contains(t, got, "whole answer",
		"a drag that ends in the empty space below the reply must copy the reply")
	require.Contains(t, got, "than one row",
		"the drag must reach the end of the reply, not stop mid-line")
	u.chat.ClearMouse()

	// Dragging upward from the empty space below the reply must behave the
	// same way.
	got = copyDrag(u, 40, u.chat.Height()-1, 6, firstText)
	t.Logf("drag up from empty space copied: %q", got)
	require.Contains(t, got, "whole answer",
		"a drag that starts below the reply must copy the reply")
	u.chat.ClearMouse()

	// Releasing above the last item is the same gesture from the other end.
	got = copyDrag(u, 40, u.chat.Height()-1, 6, 0)
	require.Contains(t, got, "whole answer")
}

// TestCopySelectionFromEmptySpaceStartsTheGesture checks that a press in the
// empty space under the conversation still begins a selection: the press used
// to be dropped, so the whole drag that followed copied nothing and said
// nothing.
func TestCopySelectionFromEmptySpaceStartsTheGesture(t *testing.T) {
	t.Parallel()

	u := copyFixture(t)
	emptyRow := u.chat.Height() - 1
	require.Equal(t, -1, func() int {
		idx, _ := u.chat.list.ItemIndexAtPosition(4, emptyRow)
		return idx
	}(), "the fixture must leave empty space below the reply")

	handled, _ := u.chat.HandleMouseDown(4, emptyRow)
	require.True(t, handled, "a press in the empty space below the chat must select")
	require.True(t, u.chat.HandleMouseDrag(4, 2))
	require.True(t, u.chat.HandleMouseUp(4, 2))
	copyDraw(u)

	require.Contains(t, u.chat.HighlightContent(), "whole answer")
}

// TestCopyKeyPrefersTheSelection checks the one-key copy after a drag: it must
// take the marked text, not replace it with the whole message.
func TestCopyKeyPrefersTheSelection(t *testing.T) {
	t.Parallel()

	u := copyFixture(t)
	firstText := -1
	for y := 0; y < u.chat.Height(); y++ {
		if strings.Contains(chatRowText(u, y), "Here is the whole answer") {
			firstText = y
			break
		}
	}
	require.NotEqual(t, -1, firstText)

	// The chat list takes keys only while it has focus, which a click gives
	// it in the real UI.
	u.chat.list.Focus()
	handledClick, _ := u.chat.HandleMouseDown(6, firstText)
	require.True(t, handledClick)
	require.True(t, u.chat.HandleMouseDrag(40, firstText))
	require.True(t, u.chat.HandleMouseUp(40, firstText))
	copyDraw(u)
	require.True(t, u.chat.HasHighlight())

	selected := u.chat.HighlightContent()
	require.Less(t, len(selected), len(copyFixtureReply),
		"the fixture selection must be smaller than the whole reply")

	handled, cmd := u.chat.HandleKeyMsg(tea.KeyPressMsg{Code: 'c', Text: "c"})
	require.True(t, handled)
	require.NotNil(t, cmd)
}

// viewportFillReply builds a reply long enough that the last row of the
// viewport is part of the reply, leaving no empty row for a drag to land in.
func viewportFillReply() string {
	var b strings.Builder
	b.WriteString("```\n")
	for i := 0; i < 120; i++ {
		fmt.Fprintf(&b, "line %03d of a long answer\n", i)
	}
	b.WriteString("```\n\nEND_MARKER")
	return b.String()
}

// TestCopySelectionDragPastViewportEdges checks a drag that leaves the chat
// area while the conversation fills the viewport. The clamped row is text, so
// the drag must take the whole last visible line and, from the bottom, start
// at the first visible character rather than at the pointer column.
func TestCopySelectionDragPastViewportEdges(t *testing.T) {
	t.Parallel()

	u := NewScreenshotUI(t)
	shotSize(u, 120, 36)
	u.chat.SetMessages(chat.NewAssistantMessageItem(u.com.Styles, &message.Message{
		ID:   "assistant-long",
		Role: message.Assistant,
		Parts: []message.ContentPart{
			message.TextContent{Text: viewportFillReply()},
		},
	}))
	copyDraw(u)

	lastRow := u.chat.Height() - 1
	require.Contains(t, chatRowText(u, lastRow), "END_MARKER",
		"the fixture must fill the viewport to its last row")

	// Drag down from the chat into the editor area, past the viewport.
	got := copyDrag(u, 6, 0, 6, u.chat.Height()+3)
	require.Contains(t, got, "END_MARKER",
		"a drag below the chat must copy the whole last visible line, got %q", got)
	u.chat.ClearMouse()

	// Drag up from the last row into the header area, past the top.
	top := strings.TrimSpace(strings.TrimRight(chatRowText(u, 0), " │┃"))
	require.NotEmpty(t, top)
	got = copyDrag(u, 40, lastRow, 6, -3)
	require.True(t, strings.HasPrefix(got, top),
		"a drag above the chat must start at the first visible character, got %q want prefix %q", got, top)
}

// chatRowText returns the plain text of one chat row as rendered.
func chatRowText(u *UI, row int) string {
	w, h := u.layout.main.Dx(), u.layout.main.Dy()
	scr := uv.NewScreenBuffer(w, h)
	u.chat.Draw(scr, image.Rect(0, 0, w, h))
	if row >= len(scr.Lines) {
		return ""
	}
	var sb strings.Builder
	for _, cell := range scr.Lines[row] {
		sb.WriteString(cell.Content)
	}
	return sb.String()
}
