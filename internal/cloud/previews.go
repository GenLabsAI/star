package cloud

import (
	"context"
	"encoding/json"
	"fmt"
	"log/slog"
	"net/http"
	"net/url"
	"os"
	"strings"

	"github.com/charmbracelet/crush/internal/preview"
)

// PreviewAPIBaseURL is where the preview edge lives. Production mounts
// the edge next to the session routes, so the default is the agent API
// base; DECA_PREVIEW_API_BASE_URL points the preview client at an edge
// served from another origin (a separate host, or a local reference
// edge) without moving the cloud session routes with it.
func PreviewAPIBaseURL() string {
	if base := strings.TrimSpace(os.Getenv("DECA_PREVIEW_API_BASE_URL")); base != "" {
		return strings.TrimRight(base, "/")
	}
	return APIBaseURL()
}

// NewUserClient builds a client from the ambient credentials, for calls
// that are not tied to a model (previews).
func NewUserClient() *Client {
	return NewClient(PreviewAPIBaseURL(), os.Getenv("DECA_API_KEY"), os.Getenv("DECA_AGENT_WORKER_TOKEN"))
}

// ListPreviews returns the live previews the environment published for a
// chat session. The edge revokes them when the environment is disposed,
// so an empty list means there is nothing to open.
func (c *Client) ListPreviews(ctx context.Context, chatSessionID string) ([]preview.Preview, error) {
	if strings.TrimSpace(chatSessionID) == "" {
		return nil, nil
	}
	path := "/deca/v1/preview/session?chat_session_id=" + url.QueryEscape(chatSessionID)
	body, status, err := c.do(ctx, http.MethodGet, path, false, nil)
	if err != nil {
		return nil, err
	}
	if status != http.StatusOK {
		return nil, fmt.Errorf("Preview list failed: HTTP %d: %s", status, truncate(string(body), 200))
	}
	var out struct {
		Previews []preview.Preview `json:"previews"`
	}
	if err := json.Unmarshal(body, &out); err != nil {
		return nil, fmt.Errorf("Failed to decode previews: %w", err)
	}
	live := out.Previews[:0]
	for _, p := range out.Previews {
		if preview.IsBrowserDebugProcess(p.Process) {
			// A browser's remote-debugging port is a listener like any other,
			// but a link to it hands out control of the browser instead of the
			// app. Revoke it so the URL stops working, and never show it.
			if err := c.RevokePreview(ctx, p.ID); err != nil {
				slog.Warn("Failed to revoke a browser debug port", "preview", p.ID, "error", err)
			}
			continue
		}
		if err := p.Validate(); err != nil {
			// A malformed preview is dropped rather than shown as a link
			// that could not work.
			slog.Warn("Ignoring invalid preview", "preview", p.ID, "port", p.Port, "error", err)
			continue
		}
		live = append(live, p)
	}
	return live, nil
}

// RevokePreview takes one preview down.
func (c *Client) RevokePreview(ctx context.Context, id string) error {
	if strings.TrimSpace(id) == "" {
		return nil
	}
	body, status, err := c.do(ctx, http.MethodDelete, "/deca/v1/preview/session/"+url.PathEscape(id), false, nil)
	if err != nil {
		return err
	}
	if status == http.StatusNoContent || status == http.StatusNotFound {
		return nil
	}
	return fmt.Errorf("Preview revoke failed: HTTP %d: %s", status, truncate(string(body), 200))
}

// RevokePreviews takes every preview for a session down at once.
func (c *Client) RevokePreviews(ctx context.Context, chatSessionID string) error {
	if strings.TrimSpace(chatSessionID) == "" {
		return nil
	}
	path := "/deca/v1/preview/session?chat_session_id=" + url.QueryEscape(chatSessionID)
	body, status, err := c.do(ctx, http.MethodDelete, path, false, nil)
	if err != nil {
		return err
	}
	if status == http.StatusNoContent || status == http.StatusNotFound {
		return nil
	}
	return fmt.Errorf("Preview teardown failed: HTTP %d: %s", status, truncate(string(body), 200))
}
