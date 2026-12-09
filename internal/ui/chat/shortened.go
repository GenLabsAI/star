package chat

import (
	"fmt"
	"strings"
	"sync/atomic"

	"charm.land/lipgloss/v2"
	"github.com/charmbracelet/crush/internal/ui/list"
	"github.com/charmbracelet/crush/internal/ui/styles"
)

// shortenedSeq gives every note an ID of its own.
var shortenedSeq atomic.Int64

// ShortenedItem is the note that says an account event was cut to fit the
// 256 KiB limit. It exists so a reader never believes the stored copy is
// the whole text: what ran is longer than what the account keeps.
type ShortenedItem struct {
	*list.Versioned
	*cachedMessageItem

	id   string
	note string
	sty  *styles.Styles
}

var _ MessageItem = (*ShortenedItem)(nil)

// NewShortenedItem builds the note for one cut event.
func NewShortenedItem(sty *styles.Styles, note string) MessageItem {
	return &ShortenedItem{
		Versioned:         list.NewVersioned(),
		cachedMessageItem: &cachedMessageItem{},
		id:                fmt.Sprintf("shortened-%d", shortenedSeq.Add(1)),
		note:              note,
		sty:               sty,
	}
}

// ID implements MessageItem.
func (s *ShortenedItem) ID() string { return s.id }

// FilterValue implements the list's filter interface.
func (s *ShortenedItem) FilterValue() string { return s.note }

// RawRender implements MessageItem.
func (s *ShortenedItem) RawRender(width int) string {
	innerWidth := max(0, width-MessageLeftPaddingTotal)
	if cached, _, ok := s.getCachedRender(innerWidth); ok {
		return cached
	}
	content := s.sty.Messages.ShellTruncation.Render(s.note)
	s.setCachedRender(content, innerWidth, lipgloss.Height(content))
	return content
}

// Render implements MessageItem.
func (s *ShortenedItem) Render(width int) string {
	// Same left gutter the tool items use, so the note lines up with the
	// transcript around it.
	prefix := s.sty.Messages.ToolCallBlurred.Render()
	lines := strings.Split(s.RawRender(width), "\n")
	for i, line := range lines {
		lines[i] = prefix + line
	}
	return strings.Join(lines, "\n")
}
