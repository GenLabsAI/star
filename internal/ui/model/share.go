package model

import (
	"context"
	"errors"
	"fmt"
	"strings"

	tea "charm.land/bubbletea/v2"
	"github.com/charmbracelet/crush/internal/threads"
	"github.com/charmbracelet/crush/internal/ui/util"
)

// threadSharer is the workspace capability behind /share. Optional, so
// client/server mode still builds.
type threadSharer interface {
	ShareThread(ctx context.Context, sessionID, role string) (threads.Share, error)
	RevokeThreadShare(ctx context.Context, sessionID string) (bool, error)
}

// shareResultMsg carries the result of /share into Update.
type shareResultMsg struct {
	role    string
	share   threads.Share
	revoked bool
	err     error
}

func (m *UI) shareFor() threadSharer {
	if m.com == nil || m.com.Workspace == nil {
		return nil
	}
	sharer, _ := m.com.Workspace.(threadSharer)
	return sharer
}

// handleShareSubmit intercepts /share commands. It reports whether it
// handled the submission:
//
//	/share                  view link (the safe default)
//	/share view|comment|prompt  link with that role
//	/share off              turn the link off now
func (m *UI) handleShareSubmit(content string) (bool, tea.Cmd) {
	trimmed := strings.TrimSpace(content)
	if trimmed != "/share" && !strings.HasPrefix(trimmed, "/share ") {
		return false, nil
	}
	arg := strings.ToLower(strings.TrimSpace(strings.TrimPrefix(trimmed, "/share")))
	sessionID := m.currentSessionID()
	if sessionID == "" {
		return true, util.ReportError(errors.New("Open a session before sharing it"))
	}
	sharer := m.shareFor()
	if sharer == nil {
		return true, util.ReportError(errors.New("Sharing needs a local workspace (unavailable in client/server mode)"))
	}
	switch arg {
	case "", "on":
		arg = threads.ShareRoleView
	case "off", "stop", "revoke":
		return true, func() tea.Msg {
			revoked, err := sharer.RevokeThreadShare(context.Background(), sessionID)
			return shareResultMsg{revoked: revoked, err: err}
		}
	case threads.ShareRoleView, threads.ShareRoleComment, threads.ShareRolePrompt:
	default:
		return true, util.ReportInfo("Usage: /share [view|comment|prompt|off]")
	}
	role := arg
	return true, func() tea.Msg {
		share, err := sharer.ShareThread(context.Background(), sessionID, role)
		return shareResultMsg{role: role, share: share, err: err}
	}
}

// shareInfoText is the line shown when a link is created or revoked.
func shareInfoText(msg shareResultMsg) string {
	if msg.revoked {
		return "Share link turned off — the old link stops working now."
	}
	role := msg.share.Role
	if role == "" {
		role = msg.role
	}
	return fmt.Sprintf("Shared thread (%s): %s", role, msg.share.Link())
}
