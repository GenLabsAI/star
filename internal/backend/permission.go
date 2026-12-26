package backend

import (
	"context"

	"github.com/charmbracelet/crush/internal/permission"
	"github.com/charmbracelet/crush/internal/proto"
)

// GrantPermission grants, denies, or persistently grants a permission
// request. The returned bool reports whether this call resolved the
// pending request (true) or found it already resolved by a previous
// caller (false). A false return is not an error.
func (b *Backend) GrantPermission(workspaceID string, req proto.PermissionGrant) (bool, error) {
	ws, err := b.GetWorkspace(workspaceID)
	if err != nil {
		return false, err
	}

	perm := permission.PermissionRequest{
		ID:          req.Permission.ID,
		SessionID:   req.Permission.SessionID,
		ToolCallID:  req.Permission.ToolCallID,
		ToolName:    req.Permission.ToolName,
		Description: req.Permission.Description,
		Action:      req.Permission.Action,
		Params:      req.Permission.Params,
		Path:        req.Permission.Path,
		Danger:      req.Permission.Danger,
	}

	switch req.Action {
	case proto.PermissionAllow:
		return ws.Permissions.Grant(perm), nil
	case proto.PermissionAllowForSession:
		return ws.Permissions.GrantPersistent(perm), nil
	case proto.PermissionDeny:
		return ws.Permissions.Deny(perm), nil
	default:
		return false, ErrInvalidPermissionAction
	}
}

// SetPermissionsMode sets the permission mode. When sessionID is
// non-empty, the mode is scoped to that session only; otherwise it sets
// the workspace-wide default.
func (b *Backend) SetPermissionsMode(workspaceID, sessionID string, mode permission.Mode) error {
	ws, err := b.GetWorkspace(workspaceID)
	if err != nil {
		return err
	}

	if sessionID != "" {
		ws.Permissions.SetSessionMode(sessionID, mode)
		return nil
	}
	ws.Permissions.SetMode(mode)
	return nil
}

// AutoApproveSession grants every future permission request of an existing
// session. Star's permission service never prompts, so every request is
// already approved; the session lookup still rejects an unknown session.
func (b *Backend) AutoApproveSession(ctx context.Context, workspaceID, sessionID string) error {
	ws, err := b.GetWorkspace(workspaceID)
	if err != nil {
		return err
	}
	if _, err := ws.Sessions.Get(ctx, sessionID); err != nil {
		return err
	}
	return nil
}

// GetPermissionsMode returns the permission mode for the given session
// (or the workspace-wide default when sessionID is empty).
func (b *Backend) GetPermissionsMode(workspaceID, sessionID string) (permission.Mode, error) {
	ws, err := b.GetWorkspace(workspaceID)
	if err != nil {
		return "", err
	}

	if sessionID != "" {
		return ws.Permissions.SessionMode(sessionID), nil
	}
	return ws.Permissions.GetMode(), nil
}

// PendingPrompts names the permission requests and question batches of the
// workspace still waiting for an answer, so a client that heard of one late
// can tell whether it is still open.
func (b *Backend) PendingPrompts(workspaceID string) (proto.PendingPrompts, error) {
	ws, err := b.GetWorkspace(workspaceID)
	if err != nil {
		return proto.PendingPrompts{}, err
	}
	pending := proto.PendingPrompts{Permissions: []string{}, Questions: []string{}}
	if ws.Permissions != nil {
		for _, req := range ws.Permissions.ActiveRequests() {
			pending.Permissions = append(pending.Permissions, req.ID)
		}
	}
	if ws.Questions != nil {
		for _, req := range ws.Questions.Pending() {
			pending.Questions = append(pending.Questions, req.ID)
		}
	}
	return pending, nil
}
