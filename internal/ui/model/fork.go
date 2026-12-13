package model

import (
	"context"
	"errors"
	"strings"

	tea "charm.land/bubbletea/v2"
	"github.com/charmbracelet/crush/internal/fork"
	"github.com/charmbracelet/crush/internal/message"
	"github.com/charmbracelet/crush/internal/ui/dialog"
	"github.com/charmbracelet/crush/internal/ui/util"
)

// forkPointsLoadedMsg carries the fork points for the dialog. Messages are
// read off the Update goroutine because a long transcript is expensive.
type forkPointsLoadedMsg struct {
	sessionID string
	points    []dialog.ForkPoint
}

// forkCreatedMsg reports that a fork session was created and should be loaded.
type forkCreatedMsg struct {
	sessionID string
}

// forkPreviewLimit bounds the snippet shown per message in the fork dialog.
const forkPreviewLimit = 160

// loadForkPoints reads the current session's transcript and builds the
// newest-first list of messages the user can fork from.
func (m *UI) loadForkPoints(sessionID string) tea.Cmd {
	return func() tea.Msg {
		msgs, err := m.com.Workspace.ListMessages(context.Background(), sessionID)
		if err != nil {
			return util.ReportError(err)()
		}
		return forkPointsLoadedMsg{sessionID: sessionID, points: forkPointsFromMessages(msgs)}
	}
}

// forkPointsFromMessages builds the newest-first list of fork points. Only a
// message the shared fork also accepts as a point is offered, so the dialog
// cannot name a point the fork then refuses.
func forkPointsFromMessages(msgs []message.Message) []dialog.ForkPoint {
	points := make([]dialog.ForkPoint, 0, len(msgs))
	for i := len(msgs) - 1; i >= 0; i-- {
		msg := msgs[i]
		if !fork.IsPoint(msg) {
			continue
		}
		preview := forkPreview(msg.Content().Text)
		if preview == "" {
			continue
		}
		points = append(points, dialog.ForkPoint{
			MessageID: msg.ID,
			Role:      forkRoleLabel(msg.Role),
			Preview:   preview,
			Newest:    len(points) == 0,
		})
	}
	return points
}

// forkSession creates the forked session and reports its ID so Update can
// switch to it. The copy runs off the Update goroutine.
//
// The workspace runs the shared fork, so the copy carries the same history
// and the refusals read as the sentences Star Desktop and `star run --fork`
// show. The one thing only the terminal knows is whether the conversation
// runs on the cloud, so it refuses that here, in the same words.
func (m *UI) forkSession(sessionID, messageID string) tea.Cmd {
	// Read on the Update goroutine: cloud mode lives in a map the UI writes.
	cloud := m.cloudModeFor(sessionID)
	return func() tea.Msg {
		if cloud {
			return util.ReportError(fork.ErrCloud)()
		}
		forked, err := m.com.Workspace.ForkSession(context.Background(), sessionID, messageID)
		if err != nil {
			return util.ReportError(errors.New(fork.Message(err)))()
		}
		return forkCreatedMsg{sessionID: forked.ID}
	}
}

// forkReport is what the terminal says after a fork. The copy runs on this
// machine and keeps working on its own, like the one `star run --fork` and
// Star Desktop make.
const forkReport = "Forked conversation"

// forkPreview collapses whitespace and truncates a message so the dialog shows
// a readable preamble instead of a wall of markdown.
func forkPreview(text string) string {
	text = strings.Join(strings.Fields(text), " ")
	runes := []rune(text)
	if len(runes) > forkPreviewLimit {
		return string(runes[:forkPreviewLimit-1]) + "…"
	}
	return text
}

func forkRoleLabel(role message.MessageRole) string {
	switch role {
	case message.User:
		return "You"
	case message.Assistant:
		return "Assistant"
	default:
		return string(role)
	}
}
