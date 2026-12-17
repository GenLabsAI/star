package threads

// Share links make one thread readable, and optionally writable, by
// anyone who has the link (GenLabsAI/star#44). The link is explicit and
// revocable: one active link per thread, and revoking it is immediate.

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/url"
)

const (
	ShareRoleView    = "view"
	ShareRoleComment = "comment"
	ShareRolePrompt  = "prompt"
)

// ErrShareNeedsSignIn is returned when there is no account credential.
var ErrShareNeedsSignIn = errors.New("Sharing needs a sign-in: run `star login`, or set DECA_API_KEY")

// Share is one thread's active link as the API carries it.
type Share struct {
	ThreadID  string `json:"thread_id"`
	Token     string `json:"token"`
	Role      string `json:"role"`
	URL       string `json:"url"`
	CreatedAt string `json:"created_at"`
	RevokedAt string `json:"revoked_at"`
}

// ValidShareRole reports whether role is one the API accepts.
func ValidShareRole(role string) bool {
	switch role {
	case ShareRoleView, ShareRoleComment, ShareRolePrompt:
		return true
	}
	return false
}

// Link is the URL to hand to someone. It falls back to the raw token if
// the server did not build a URL.
func (s Share) Link() string {
	if s.URL != "" {
		return s.URL
	}
	return s.Token
}

// ShareThread creates or updates the thread's one active share link.
func (c *Client) ShareThread(ctx context.Context, threadID, role string) (Share, error) {
	if !ValidShareRole(role) {
		return Share{}, fmt.Errorf("Share role must be view, comment or prompt")
	}
	path := threadsRoute + "/" + url.PathEscape(threadID) + "/share"
	body, status, err := c.do(ctx, http.MethodPut, path, nil, map[string]any{
		"role": role,
	})
	if err != nil {
		return Share{}, err
	}
	if status != http.StatusOK {
		return Share{}, &StatusError{Status: status, Body: string(body)}
	}
	var decoded struct {
		Share Share `json:"share"`
	}
	if err := json.Unmarshal(body, &decoded); err != nil {
		return Share{}, fmt.Errorf("Failed to decode the share link: %w", err)
	}
	return decoded.Share, nil
}

// RevokeThreadShare turns off the thread's active share link.
func (c *Client) RevokeThreadShare(ctx context.Context, threadID string) (bool, error) {
	path := threadsRoute + "/" + url.PathEscape(threadID) + "/share"
	body, status, err := c.do(ctx, http.MethodDelete, path, nil, nil)
	if err != nil {
		return false, err
	}
	if status != http.StatusOK {
		return false, &StatusError{Status: status, Body: string(body)}
	}
	var decoded struct {
		Revoked bool `json:"revoked"`
	}
	if err := json.Unmarshal(body, &decoded); err != nil {
		return false, fmt.Errorf("Failed to decode the revoke result: %w", err)
	}
	return decoded.Revoked, nil
}

// ShareThread makes the session's account thread shareable with one role
// and returns its link. Signed out, it says so instead of calling home.
func (r *Recorder) ShareThread(ctx context.Context, sessionID, role string) (Share, error) {
	client, ok := r.accountClient()
	if !ok {
		return Share{}, ErrShareNeedsSignIn
	}
	threadID := r.ThreadID(ctx, sessionID)
	if threadID == "" {
		return Share{}, errors.New("Could not make the account thread for this session")
	}
	return client.ShareThread(ctx, threadID, role)
}

// RevokeThreadShare turns off the active link of the session's thread.
// A session with no account thread has nothing to revoke.
func (r *Recorder) RevokeThreadShare(ctx context.Context, sessionID string) (bool, error) {
	client, ok := r.accountClient()
	if !ok {
		return false, ErrShareNeedsSignIn
	}
	threadID := r.ThreadIDFor(sessionID)
	if threadID == "" {
		return false, nil
	}
	return client.RevokeThreadShare(ctx, threadID)
}
