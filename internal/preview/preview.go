// Package preview publishes ports from a cloud machine as short-lived
// URLs. The environment owns the URL: a preview is created when a
// process starts listening and is revoked when that process exits, when
// the chat session ends or when its time to live runs out. Nothing here
// is a bare open tunnel: every URL carries an unguessable capability
// token and the proxy only ever reaches the one port it was created for.
package preview

import (
	"errors"
	"fmt"
	"net/url"
	"strings"
	"sync"
	"time"
)

// Preview is one published port.
type Preview struct {
	// ID identifies the preview on the edge, and is what Revoke takes.
	ID string `json:"id"`
	// Port is the port on the cloud machine.
	Port int `json:"port"`
	// URL is the public, capability-bearing address. It is a secret: do
	// not log it in full, and do not put it in files that outlive the
	// session.
	URL string `json:"url"`
	// Process is the process name behind the listener, for display.
	Process string `json:"process,omitempty"`
	// OpenedAt is when the edge published the port.
	OpenedAt time.Time `json:"opened_at"`
	// ExpiresAt is when the edge revokes the URL on its own, even if the
	// process and the environment are still alive.
	ExpiresAt time.Time `json:"expires_at"`
}

// Validate checks a preview before it reaches the UI or a log.
func (p Preview) Validate() error {
	if strings.TrimSpace(p.ID) == "" {
		return errors.New("preview has no id")
	}
	if p.Port < 1 || p.Port > 65535 {
		return fmt.Errorf("preview port %d is out of range", p.Port)
	}
	return ValidateURL(p.URL)
}

// ValidateURL accepts only an absolute http(s) URL with no embedded
// credentials. A preview URL that carries userinfo would leak one secret
// inside another.
func ValidateURL(raw string) error {
	u, err := url.Parse(strings.TrimSpace(raw))
	if err != nil {
		return fmt.Errorf("preview URL is not a URL: %w", err)
	}
	if u.Scheme != "http" && u.Scheme != "https" {
		return fmt.Errorf("preview URL scheme %q is not http or https", u.Scheme)
	}
	if u.Host == "" {
		return errors.New("preview URL has no host")
	}
	if u.User != nil {
		return errors.New("preview URL must not embed credentials")
	}
	return nil
}

// Registry is the session-scoped set of previews the UI reads. It only
// remembers what the edge last reported, so a revoked preview disappears
// on the next poll instead of being assumed alive.
type Registry struct {
	mu        sync.RWMutex
	bySession map[string][]Preview
}

// Replace stores the latest list for a session and returns the previews
// that were not there before, so callers can announce only new URLs.
func (r *Registry) Replace(sessionID string, list []Preview) []Preview {
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.bySession == nil {
		r.bySession = make(map[string][]Preview)
	}
	known := make(map[string]struct{}, len(r.bySession[sessionID]))
	for _, p := range r.bySession[sessionID] {
		known[p.ID] = struct{}{}
	}
	var added []Preview
	for _, p := range list {
		if _, ok := known[p.ID]; !ok {
			added = append(added, p)
		}
	}
	r.bySession[sessionID] = append([]Preview(nil), list...)
	return added
}

// List returns the previews last reported for a session.
func (r *Registry) List(sessionID string) []Preview {
	r.mu.RLock()
	defer r.mu.RUnlock()
	return append([]Preview(nil), r.bySession[sessionID]...)
}

// Clear forgets a session's previews, e.g. after they were revoked or the
// session was deleted.
func (r *Registry) Clear(sessionID string) {
	r.mu.Lock()
	defer r.mu.Unlock()
	delete(r.bySession, sessionID)
}

// IsBrowserDebugProcess reports whether the listener behind a preview is a
// browser's debugging endpoint rather than the thing the user built. A
// cloud agent drives a browser there, and a link to its debug port hands
// out control of the browser instead of a view of the app.
func IsBrowserDebugProcess(name string) bool {
	n := strings.ToLower(name)
	for _, marker := range []string{"chrome", "chromium", "agent-browser", "headless_shell", "playwright"} {
		if strings.Contains(n, marker) {
			return true
		}
	}
	return false
}
