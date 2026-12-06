// Package edge is a reference implementation of the preview edge: the
// HTTPS host that turns a port inside an environment into a shareable
// URL. Production runs this inside the GenLabs API, next to the session
// routes; the reference binary in tools/previewedge runs the same code
// locally so the whole loop can be exercised without a cloud machine.
//
// The contract:
//
//	POST   /v1/preview/session           {"chat_session_id","port","process"} -> {"preview"}
//	GET    /v1/preview/session?chat_session_id=...                             -> {"previews"}
//	DELETE /v1/preview/session/{id}                                            -> 204
//	DELETE /v1/preview/session?chat_session_id=...                             -> 204
//	ANY    /p/{token}/...                proxies to 127.0.0.1:{port}
//
// Control calls authenticate with the platform's bearer token. The
// public path authenticates by capability only: an unguessable token in
// the URL, which is what makes the URL shareable without handing out an
// environment credential. Tokens are 256 bits, scoped to one port, and
// die with the process, the session or the TTL.
package edge

import (
	"crypto/rand"
	"crypto/subtle"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"log/slog"
	"net/http"
	"net/http/httputil"
	"net/url"
	"strings"
	"sync"
	"time"

	"github.com/charmbracelet/crush/internal/preview"
)

// Config configures an Edge.
type Config struct {
	// PublicBase is the origin URLs are built from, e.g.
	// https://api.genlabs.dev. It must not end in a slash.
	PublicBase string
	// AdminToken authenticates the control routes. Empty disables them.
	AdminToken string
	// TTL bounds a preview's life even while its process keeps running.
	// Zero means 12 hours.
	TTL time.Duration
	// Now overrides the clock in tests.
	Now func() time.Time
}

// record is the edge's private state for one published port.
type record struct {
	preview preview.Preview
	session string
	token   string
}

// Edge is the preview host. It is safe for concurrent use.
type Edge struct {
	cfg Config

	mu        sync.Mutex
	byID      map[string]*record
	byToken   map[string]*record
	byPort    map[string]*record // session|port
	lastSweep time.Time
}

// New returns an edge. It never performs I/O.
func New(cfg Config) *Edge {
	cfg.PublicBase = strings.TrimRight(cfg.PublicBase, "/")
	if cfg.TTL <= 0 {
		cfg.TTL = 12 * time.Hour
	}
	if cfg.Now == nil {
		cfg.Now = time.Now
	}
	return &Edge{
		cfg:     cfg,
		byID:    make(map[string]*record),
		byToken: make(map[string]*record),
		byPort:  make(map[string]*record),
	}
}

// Handler returns the edge's HTTP routes. The platform mounts them at
// /deca/v1 next to the session routes; /v1 keeps the reference binary
// and tests short.
func (e *Edge) Handler() http.Handler {
	mux := http.NewServeMux()
	for _, prefix := range []string{"/v1", "/deca/v1"} {
		mux.HandleFunc(prefix+"/preview/session", e.handleSession)
		mux.HandleFunc(prefix+"/preview/session/", e.handlePreview)
	}
	mux.HandleFunc("/p/", e.handleProxy)
	return mux
}

func (e *Edge) now() time.Time { return e.cfg.Now() }

// sweep drops expired previews. It runs opportunistically on every
// request, which is enough for a reference edge and avoids a goroutine
// that outlives its server in tests.
func (e *Edge) sweep(now time.Time) {
	if now.Sub(e.lastSweep) < time.Second {
		return
	}
	e.lastSweep = now
	for id, rec := range e.byID {
		if !rec.preview.ExpiresAt.IsZero() && now.After(rec.preview.ExpiresAt) {
			e.dropLocked(id)
		}
	}
}

func (e *Edge) dropLocked(id string) *record {
	rec, ok := e.byID[id]
	if !ok {
		return nil
	}
	delete(e.byID, id)
	delete(e.byToken, rec.token)
	delete(e.byPort, portKey(rec.session, rec.preview.Port))
	return rec
}

func portKey(session string, port int) string {
	return session + "|" + fmt.Sprint(port)
}

func (e *Edge) handleSession(w http.ResponseWriter, r *http.Request) {
	if !e.authorized(r) {
		http.Error(w, "unauthorized", http.StatusUnauthorized)
		return
	}
	switch r.Method {
	case http.MethodPost:
		e.create(w, r)
	case http.MethodGet:
		e.list(w, r)
	case http.MethodDelete:
		e.revokeSession(w, r)
	default:
		w.Header().Set("Allow", "GET, POST, DELETE")
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
	}
}

type createRequest struct {
	ChatSessionID string `json:"chat_session_id"`
	Port          int    `json:"port"`
	Process       string `json:"process"`
}

func (e *Edge) create(w http.ResponseWriter, r *http.Request) {
	var req createRequest
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 4096)).Decode(&req); err != nil {
		http.Error(w, "invalid body", http.StatusBadRequest)
		return
	}
	req.ChatSessionID = strings.TrimSpace(req.ChatSessionID)
	if req.ChatSessionID == "" || len(req.ChatSessionID) > 128 {
		http.Error(w, "chat_session_id is required", http.StatusBadRequest)
		return
	}
	if req.Port < 1 || req.Port > 65535 {
		http.Error(w, "port is out of range", http.StatusBadRequest)
		return
	}

	now := e.now()
	e.mu.Lock()
	e.sweep(now)
	if rec, ok := e.byPort[portKey(req.ChatSessionID, req.Port)]; ok {
		out := rec.preview
		e.mu.Unlock()
		writeJSON(w, http.StatusOK, map[string]any{"preview": out})
		return
	}
	token, err := newSecret(32)
	if err != nil {
		e.mu.Unlock()
		http.Error(w, "failed to mint a token", http.StatusInternalServerError)
		return
	}
	id, err := newSecret(12)
	if err != nil {
		e.mu.Unlock()
		http.Error(w, "failed to mint an id", http.StatusInternalServerError)
		return
	}
	rec := &record{
		preview: preview.Preview{
			ID:        id,
			Port:      req.Port,
			URL:       e.cfg.PublicBase + "/p/" + token + "/",
			Process:   req.Process,
			OpenedAt:  now,
			ExpiresAt: now.Add(e.cfg.TTL),
		},
		session: req.ChatSessionID,
		token:   token,
	}
	e.byID[id] = rec
	e.byToken[token] = rec
	e.byPort[portKey(req.ChatSessionID, req.Port)] = rec
	e.mu.Unlock()

	slog.Info("Preview published", "preview", id, "port", req.Port, "process", req.Process, "session", req.ChatSessionID)
	writeJSON(w, http.StatusOK, map[string]any{"preview": rec.preview})
}

func (e *Edge) list(w http.ResponseWriter, r *http.Request) {
	sessionID := strings.TrimSpace(r.URL.Query().Get("chat_session_id"))
	if sessionID == "" {
		http.Error(w, "chat_session_id is required", http.StatusBadRequest)
		return
	}
	now := e.now()
	e.mu.Lock()
	e.sweep(now)
	out := make([]preview.Preview, 0, 4)
	for _, rec := range e.byID {
		if rec.session == sessionID {
			out = append(out, rec.preview)
		}
	}
	e.mu.Unlock()
	writeJSON(w, http.StatusOK, map[string]any{"previews": out})
}

func (e *Edge) revokeSession(w http.ResponseWriter, r *http.Request) {
	sessionID := strings.TrimSpace(r.URL.Query().Get("chat_session_id"))
	if sessionID == "" {
		http.Error(w, "chat_session_id is required", http.StatusBadRequest)
		return
	}
	e.mu.Lock()
	for id, rec := range e.byID {
		if rec.session == sessionID {
			e.dropLocked(id)
		}
	}
	e.mu.Unlock()
	w.WriteHeader(http.StatusNoContent)
}

func (e *Edge) handlePreview(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodDelete {
		w.Header().Set("Allow", "DELETE")
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}
	if !e.authorized(r) {
		http.Error(w, "unauthorized", http.StatusUnauthorized)
		return
	}
	_, id, _ := strings.Cut(r.URL.Path, "/preview/session/")
	if id == "" || strings.Contains(id, "/") {
		http.Error(w, "unknown preview", http.StatusNotFound)
		return
	}
	e.mu.Lock()
	rec := e.dropLocked(id)
	e.mu.Unlock()
	if rec == nil {
		http.Error(w, "unknown preview", http.StatusNotFound)
		return
	}
	slog.Info("Preview revoked", "preview", id, "port", rec.preview.Port)
	w.WriteHeader(http.StatusNoContent)
}

// handleProxy is the public side. The token in the path is the only
// credential; there is nothing else to leak and nothing else to guess.
func (e *Edge) handleProxy(w http.ResponseWriter, r *http.Request) {
	rest := strings.TrimPrefix(r.URL.Path, "/p/")
	token, tail, _ := strings.Cut(rest, "/")
	if token == "" {
		http.NotFound(w, r)
		return
	}
	e.mu.Lock()
	e.sweep(e.now())
	rec, ok := e.byToken[token]
	if !ok {
		e.mu.Unlock()
		http.NotFound(w, r)
		return
	}
	target := rec.preview
	e.mu.Unlock()

	proxy := &httputil.ReverseProxy{
		Rewrite: func(pr *httputil.ProxyRequest) {
			pr.Out.URL.Scheme = "http"
			pr.Out.URL.Host = fmt.Sprintf("127.0.0.1:%d", target.Port)
			pr.Out.URL.Path = "/" + tail
			pr.Out.URL.RawPath = ""
			pr.Out.Host = pr.Out.URL.Host
			// A preview must never receive the viewer's platform
			// credential; the capability URL is the whole grant.
			pr.Out.Header.Del("Authorization")
			pr.SetXForwarded()
		},
		FlushInterval: -1,
		ModifyResponse: func(resp *http.Response) error {
			if loc := resp.Header.Get("Location"); loc != "" {
				if u, err := url.Parse(loc); err == nil && u.Host == fmt.Sprintf("127.0.0.1:%d", target.Port) {
					resp.Header.Set("Location", e.cfg.PublicBase+"/p/"+token+u.RequestURI())
				}
			}
			return nil
		},
		ErrorHandler: func(w http.ResponseWriter, r *http.Request, err error) {
			slog.Warn("Preview proxy failed", "preview", target.ID, "error", err)
			http.Error(w, "preview is not reachable", http.StatusBadGateway)
		},
	}
	proxy.ServeHTTP(w, r)
}

func (e *Edge) authorized(r *http.Request) bool {
	if e.cfg.AdminToken == "" {
		return false
	}
	got := strings.TrimPrefix(r.Header.Get("Authorization"), "Bearer ")
	return subtle.ConstantTimeCompare([]byte(got), []byte(e.cfg.AdminToken)) == 1
}

func newSecret(n int) (string, error) {
	buf := make([]byte, n)
	if _, err := rand.Read(buf); err != nil {
		return "", err
	}
	return base64.RawURLEncoding.EncodeToString(buf), nil
}

func writeJSON(w http.ResponseWriter, status int, body any) {
	w.Header().Set("Content-Type", "application/json")
	w.Header().Set("Cache-Control", "no-store")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(body)
}
