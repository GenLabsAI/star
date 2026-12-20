package search

import (
	"strings"

	"github.com/charmbracelet/crush/internal/message"
)

// Segment is one part of a message as the index stores it. Keeping the parts
// apart is what lets a hit say "your message", "command" or "tool output", and
// lets ranking weigh them differently.
type Segment struct {
	// Part is one of the Part constants.
	Part string
	// Text is what to search in that part.
	Text string
}

// ExtractSearchableText walks a message's parts and returns a single
// concatenated string containing all text suitable for full-text search
// indexing.
func ExtractSearchableText(parts []message.ContentPart) string {
	var text strings.Builder
	for _, segment := range ExtractSegments(message.User, parts) {
		text.WriteString(segment.Text)
		text.WriteByte('\n')
	}
	return text.String()
}

// ExtractSegments splits a message into the parts worth indexing, each with
// the name the search shows for it.
//
// Hidden text is left out: it is model history the user never typed, and
// searching it would return rows nobody recognises. Reasoning is kept because
// "where did we work out the timeout" is a real question, but it is weighted
// low.
func ExtractSegments(role message.MessageRole, parts []message.ContentPart) []Segment {
	segments := make([]Segment, 0, len(parts))
	for _, p := range parts {
		switch part := p.(type) {
		case message.TextContent:
			if part.Hidden {
				continue
			}
			segments = append(segments, Segment{Part: textPart(role), Text: part.Text})
		case message.ReasoningContent:
			segments = append(segments, Segment{Part: PartReasoning, Text: part.Thinking})
		case message.ToolCall:
			segments = append(segments, Segment{Part: PartCommand, Text: strings.TrimSpace(part.Name + " " + part.Input)})
		case message.ToolResult:
			segments = append(segments, Segment{Part: PartOutput, Text: part.Content})
		case message.ShellCommand:
			segments = append(segments,
				Segment{Part: PartCommand, Text: part.Command},
				Segment{Part: PartOutput, Text: part.Output},
			)
		case message.SubAgentReport:
			segments = append(segments, Segment{Part: PartOutput, Text: part.Output})
		}
	}

	kept := segments[:0]
	for _, segment := range segments {
		if strings.TrimSpace(segment.Text) == "" {
			continue
		}
		kept = append(kept, segment)
	}
	return kept
}

// textPart names text by who wrote it.
func textPart(role message.MessageRole) string {
	if role == message.User {
		return PartMessage
	}
	return PartAnswer
}
