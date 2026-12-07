// Package publisher watches a workspace for processes that start
// listening and publishes each port on an edge. It is the environment's
// half of previews: the agent starts a server the way it always does and
// the URL appears, with no command to run and nothing to remember. When
// the listener goes away, so does the URL.
package publisher

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"net/url"
	"sort"
	"strings"
	"time"

	"github.com/charmbracelet/crush/internal/ports"
	"github.com/charmbracelet/crush/internal/preview"
)

// Exposer is the edge's control API, as the publisher uses it.
type Exposer interface {
	Expose(ctx context.Context, chatSessionID string, port int, process string) (preview.Preview, error)
	Revoke(ctx context.Context, id string) error
}

// Config configures a Publisher.
type Config struct {
	// Root is the workspace to watch. Only listeners whose process runs
	// inside it are published.
	Root string
	// ChatSessionID scopes the previews to one conversation; the edge
	// revokes them together when the session ends.
	ChatSessionID string
	// Exposer publishes and revokes ports.
	Exposer Exposer
	// Interval is the polling period. Zero means 500ms.
	Interval time.Duration
	// Ignore holds ports that must never be published, e.g. the edge's
	// own control port and the harness's internal sockets.
	Ignore []int
	// ListListeners overrides socket discovery in tests.
	ListListeners func(context.Context) ([]ports.Listener, error)
	// OnChange is called with the full set of live previews whenever it
	// changes, so a caller can log or mirror it.
	OnChange func([]preview.Preview)
}

// Publisher polls the socket table and keeps the edge in step.
type Publisher struct {
	cfg      Config
	active   map[int]preview.Preview // port -> preview
	ignore   map[int]struct{}
	lastSeen map[int]string
}

// New returns a publisher. It does not start polling.
func New(cfg Config) *Publisher {
	if cfg.Interval <= 0 {
		cfg.Interval = 500 * time.Millisecond
	}
	ignore := make(map[int]struct{}, len(cfg.Ignore))
	for _, port := range cfg.Ignore {
		ignore[port] = struct{}{}
	}
	return &Publisher{cfg: cfg, active: map[int]preview.Preview{}, ignore: ignore}
}

// Run polls until ctx is canceled, then revokes everything it published.
// Revoking on the way out is what makes the URL die with the environment
// rather than dangle until the TTL.
func (p *Publisher) Run(ctx context.Context) error {
	ticker := time.NewTicker(p.cfg.Interval)
	defer ticker.Stop()
	defer p.revokeAll()

	for {
		if err := p.step(ctx); err != nil {
			slog.Warn("Preview poll failed", "error", err)
		}
		select {
		case <-ctx.Done():
			return nil
		case <-ticker.C:
		}
	}
}

func (p *Publisher) step(ctx context.Context) error {
	list := p.cfg.ListListeners
	if list == nil {
		list = ports.List
	}
	listeners, err := list(ctx)
	if err != nil {
		return err
	}
	live := ports.Within(listeners, p.cfg.Root)
	if !ports.SupportsCWD() {
		live = listeners
	}
	// One preview per port: IPv4 and IPv6 sockets report the same server.
	byPort := make(map[int]ports.Listener, len(live))
	for _, listener := range live {
		if _, skip := p.ignore[listener.Port]; skip {
			continue
		}
		if _, ok := byPort[listener.Port]; !ok {
			byPort[listener.Port] = listener
		}
	}

	changed := false
	// New listeners become previews.
	ordered := make([]int, 0, len(byPort))
	for port := range byPort {
		ordered = append(ordered, port)
	}
	sort.Ints(ordered)
	for _, port := range ordered {
		if _, ok := p.active[port]; ok {
			continue
		}
		listener := byPort[port]
		prev, err := p.cfg.Exposer.Expose(ctx, p.cfg.ChatSessionID, port, listener.Process)
		if err != nil {
			slog.Warn("Failed to publish preview", "port", port, "error", err)
			continue
		}
		p.active[port] = prev
		changed = true
		slog.Info("Preview ready", "port", port, "process", listener.Process, "url", prev.URL)
	}
	// Listeners that went away lose their URL.
	for port, prev := range p.active {
		if _, ok := byPort[port]; ok {
			continue
		}
		if err := p.cfg.Exposer.Revoke(ctx, prev.ID); err != nil {
			slog.Warn("Failed to revoke preview", "port", port, "error", err)
			continue
		}
		delete(p.active, port)
		changed = true
		slog.Info("Preview revoked", "port", port)
	}
	if changed && p.cfg.OnChange != nil {
		p.cfg.OnChange(p.List())
	}
	return nil
}

// List returns the live previews, ordered by port.
func (p *Publisher) List() []preview.Preview {
	out := make([]preview.Preview, 0, len(p.active))
	for _, prev := range p.active {
		out = append(out, prev)
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Port < out[j].Port })
	return out
}

// revokeAll tears down every preview the publisher created. It is called
// when the environment stops.
func (p *Publisher) revokeAll() {
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	for port, prev := range p.active {
		if err := p.cfg.Exposer.Revoke(ctx, prev.ID); err != nil {
			slog.Warn("Failed to revoke preview on shutdown", "port", port, "error", err)
			continue
		}
		delete(p.active, port)
	}
	if p.cfg.OnChange != nil {
		p.cfg.OnChange(nil)
	}
}

// Ensure the interface stays satisfied by the HTTP client below.
var _ Exposer = (*HTTPExposer)(nil)

// HTTPExposer talks to an edge's control API.
type HTTPExposer struct {
	BaseURL string // e.g. http://127.0.0.1:8080/v1
	Token   string
	Client  *http.Client
}

func (e *HTTPExposer) httpClient() *http.Client {
	if e.Client != nil {
		return e.Client
	}
	return &http.Client{Timeout: 10 * time.Second}
}

func (e *HTTPExposer) do(ctx context.Context, method, path string, payload any) ([]byte, int, error) {
	var body io.Reader
	if payload != nil {
		data, err := json.Marshal(payload)
		if err != nil {
			return nil, 0, fmt.Errorf("Failed to encode preview request: %w", err)
		}
		body = bytes.NewReader(data)
	}
	req, err := http.NewRequestWithContext(ctx, method, strings.TrimRight(e.BaseURL, "/")+path, body)
	if err != nil {
		return nil, 0, fmt.Errorf("Failed to build preview request: %w", err)
	}
	if payload != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	if e.Token != "" {
		req.Header.Set("Authorization", "Bearer "+e.Token)
	}
	resp, err := e.httpClient().Do(req)
	if err != nil {
		return nil, 0, fmt.Errorf("Preview edge did not answer: %w", err)
	}
	defer resp.Body.Close()
	data, err := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
	if err != nil {
		return nil, resp.StatusCode, fmt.Errorf("Failed to read preview response: %w", err)
	}
	return data, resp.StatusCode, nil
}

// Expose publishes one port and returns the URL the edge minted.
func (e *HTTPExposer) Expose(ctx context.Context, chatSessionID string, port int, process string) (preview.Preview, error) {
	data, status, err := e.do(ctx, http.MethodPost, "/preview/session", map[string]any{
		"chat_session_id": chatSessionID,
		"port":            port,
		"process":         process,
	})
	if err != nil {
		return preview.Preview{}, err
	}
	if status != http.StatusOK {
		return preview.Preview{}, fmt.Errorf("Preview edge returned HTTP %d: %s", status, strings.TrimSpace(string(data)))
	}
	var out struct {
		Preview preview.Preview `json:"preview"`
	}
	if err := json.Unmarshal(data, &out); err != nil {
		return preview.Preview{}, fmt.Errorf("Failed to decode preview: %w", err)
	}
	if err := out.Preview.Validate(); err != nil {
		return preview.Preview{}, err
	}
	return out.Preview, nil
}

// Revoke takes one preview down. A 404 means it is already gone, which
// is the state the caller wanted.
func (e *HTTPExposer) Revoke(ctx context.Context, id string) error {
	data, status, err := e.do(ctx, http.MethodDelete, "/preview/session/"+url.PathEscape(id), nil)
	if err != nil {
		return err
	}
	if status == http.StatusNoContent || status == http.StatusNotFound {
		return nil
	}
	return fmt.Errorf("Preview edge returned HTTP %d: %s", status, strings.TrimSpace(string(data)))
}
