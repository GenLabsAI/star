package workspace

import (
	"context"

	"github.com/charmbracelet/crush/internal/cloud"
	"github.com/charmbracelet/crush/internal/preview"
)

// AgentPreviews returns the previews the cloud environment published for
// this chat session. It is a cloud capability: the UI probes for it with
// a type assertion, so client/server mode simply does not have it.
func (w *AppWorkspace) AgentPreviews(ctx context.Context, sessionID string) ([]preview.Preview, error) {
	return cloud.NewUserClient().ListPreviews(ctx, sessionID)
}

// AgentRevokePreview takes one preview down before its environment goes
// away, e.g. from the TUI.
func (w *AppWorkspace) AgentRevokePreview(ctx context.Context, id string) error {
	return cloud.NewUserClient().RevokePreview(ctx, id)
}

// AgentRevokePreviews takes every preview for a session down at once.
func (w *AppWorkspace) AgentRevokePreviews(ctx context.Context, sessionID string) error {
	return cloud.NewUserClient().RevokePreviews(ctx, sessionID)
}
