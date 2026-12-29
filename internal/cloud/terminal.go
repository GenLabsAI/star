package cloud

// A terminal on the cloud machine a run lives on (GenLabsAI/star#54).
//
// The runner already holds the websocket to the API and hosts PTY
// sessions for previews, so a run terminal reuses that path: the API
// opens a durable relay session for one run and one user, mints a
// short-lived token bound to that session, and the TUI attaches to the
// relay as the browser side. Nothing is installed on the user's own
// machine.
//
// Binary frames on the relay follow the harness protocol that
// terminal_relay uses: 0x00 is PTY data, 0x01 is a resize (two uint16,
// columns then rows), 0x02 is the process exiting, 0x03 is a ping, and
// 0x04 is a preview HTTP frame. The viewer sends 0x00 and 0x01.

import (
	"context"
	"encoding/binary"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strings"
	"sync"
	"time"

	"github.com/coder/websocket"
)

// Relay frame types shared with the runner.
const (
	relayFrameData   = 0x00
	relayFrameResize = 0x01
	relayFrameExit   = 0x02
	relayFramePing   = 0x03
	relayFrameHTTP   = 0x04
)

// RunTerminal is an open terminal session on a run's machine.
type RunTerminal struct {
	RunID     string    `json:"run_id"`
	SessionID string    `json:"session_id"`
	RelayURL  string    `json:"relay_url"`
	Token     string    `json:"terminal_token"`
	ExpiresAt time.Time `json:"terminal_expires_at"`
	Workdir   string    `json:"workdir"`
	Command   string    `json:"command"`
}

// Thread is one account thread record (star#52). Star creates one per
// chat the first time it needs a run, then keeps the id in memory.
type Thread struct {
	ID string `json:"id"`
}

// Run is one agent run inside a thread. A terminal attaches to a run,
// so its open and close are recorded on that run.
type Run struct {
	ID        string `json:"id"`
	ThreadID  string `json:"thread_id"`
	Machine   string `json:"machine"`
	Model     string `json:"model"`
	State     string `json:"state"`
	StartedAt string `json:"started_at"`
}

// CreateThread creates the account thread for one chat. A 404 means the
// thread routes are not deployed on this API yet.
func (c *Client) CreateThread(ctx context.Context, projectKey, title string) (Thread, error) {
	body, status, err := c.do(ctx, http.MethodPost, "/deca/v1/threads", false, map[string]any{
		"project_key": projectKey,
		"source":      "cloud",
		"title":       title,
		"visibility":  "private",
	})
	if err != nil {
		return Thread{}, err
	}
	if status == http.StatusNotFound {
		return Thread{}, errors.New("The API does not have the account thread routes yet (HTTP 404)")
	}
	if status != http.StatusCreated && status != http.StatusOK {
		return Thread{}, fmt.Errorf("Thread create failed: HTTP %d: %s", status, truncate(string(body), 300))
	}
	var out struct {
		Thread Thread `json:"thread"`
	}
	if err := json.Unmarshal(body, &out); err != nil {
		return Thread{}, fmt.Errorf("Failed to decode the thread: %w", err)
	}
	if out.Thread.ID == "" {
		return Thread{}, fmt.Errorf("Thread create returned no id: %s", truncate(string(body), 300))
	}
	return out.Thread, nil
}

// CreateRun creates the run inside a thread. The run is the record a
// terminal's open and close are attached to.
func (c *Client) CreateRun(ctx context.Context, threadID, machine, model string) (Run, error) {
	body, status, err := c.do(ctx, http.MethodPost, "/deca/v1/threads/"+url.PathEscape(threadID)+"/runs", false, map[string]any{
		"machine": machine,
		"model":   model,
	})
	if err != nil {
		return Run{}, err
	}
	if status != http.StatusCreated && status != http.StatusOK {
		return Run{}, fmt.Errorf("Run create failed: HTTP %d: %s", status, truncate(string(body), 300))
	}
	var out struct {
		Run Run `json:"run"`
	}
	if err := json.Unmarshal(body, &out); err != nil {
		return Run{}, fmt.Errorf("Failed to decode the run: %w", err)
	}
	if out.Run.ID == "" {
		return Run{}, fmt.Errorf("Run create returned no id: %s", truncate(string(body), 300))
	}
	return out.Run, nil
}

// OpenRunTerminal asks the API for a terminal on one run. The API proves
// the run belongs to this user, starts a shell in the run's working
// directory, records the open on the run, and returns the scoped token
// and relay URL for this one session.
func (c *Client) OpenRunTerminal(ctx context.Context, runID string, cols, rows int) (RunTerminal, error) {
	payload := map[string]any{
		"cols": cols,
		"rows": rows,
	}
	body, status, err := c.do(ctx, http.MethodPost, "/deca/v1/runs/"+url.PathEscape(runID)+"/terminal", false, payload)
	if err != nil {
		return RunTerminal{}, err
	}
	if status == http.StatusNotFound {
		return RunTerminal{}, errors.New("The API has no such run for this account (HTTP 404)")
	}
	if status == http.StatusForbidden {
		return RunTerminal{}, errors.New("This account does not own that run")
	}
	if status != http.StatusOK && status != http.StatusCreated {
		return RunTerminal{}, fmt.Errorf("Terminal open failed: HTTP %d: %s", status, truncate(string(body), 300))
	}
	var out RunTerminal
	if err := json.Unmarshal(body, &out); err != nil {
		return RunTerminal{}, fmt.Errorf("Failed to decode the terminal: %w", err)
	}
	if out.SessionID == "" || out.RelayURL == "" || out.Token == "" {
		return RunTerminal{}, fmt.Errorf("Terminal open returned no session: %s", truncate(string(body), 300))
	}
	out.RunID = runID
	if out.ExpiresAt.IsZero() {
		out.ExpiresAt = time.Now().Add(15 * time.Minute)
	}
	return out, nil
}

// CloseRunTerminal closes one terminal session and records the close on
// the run. A missing session counts as closed.
func (c *Client) CloseRunTerminal(ctx context.Context, runID, sessionID string) error {
	path := "/deca/v1/runs/" + url.PathEscape(runID) + "/terminal/" + url.PathEscape(sessionID)
	body, status, err := c.do(ctx, http.MethodDelete, path, false, nil)
	if err != nil {
		return err
	}
	if status == http.StatusNotFound {
		return nil
	}
	if status != http.StatusOK {
		return fmt.Errorf("Terminal close failed: HTTP %d: %s", status, truncate(string(body), 200))
	}
	return nil
}

// TerminalConn is the browser side of a run terminal. It satisfies the
// UI's TerminalConn interface without the UI depending on the cloud
// package's frame details.
type TerminalConn struct {
	conn *websocket.Conn
	ctx  context.Context
	mu   sync.Mutex
}

// DialRunTerminal attaches to an open run terminal. The scoped token
// travels in the query string: the relay refuses the socket without it,
// so the session id alone is not a capability.
func (c *Client) DialRunTerminal(ctx context.Context, term RunTerminal) (*TerminalConn, error) {
	target, err := url.Parse(term.RelayURL)
	if err != nil {
		return nil, fmt.Errorf("Failed to parse the relay URL: %w", err)
	}
	query := target.Query()
	query.Set("token", term.Token)
	target.RawQuery = query.Encode()

	dialCtx, cancel := context.WithTimeout(ctx, 30*time.Second)
	defer cancel()
	// The relay compresses when the peer offers permessage-deflate, which
	// the default client options do not: without this the socket dies on
	// the first frame with "unexpected rsv bits set".
	conn, resp, err := websocket.Dial(dialCtx, target.String(), &websocket.DialOptions{
		CompressionMode: websocket.CompressionContextTakeover,
	})
	if err != nil {
		closeDialResponse(resp)
		return nil, fmt.Errorf("Failed to connect to the run terminal: %w", err)
	}
	conn.SetReadLimit(relayReadLimit)
	return &TerminalConn{conn: conn, ctx: context.Background()}, nil
}

// Read returns the next chunk of PTY output. Control frames are handled
// here; the caller only sees bytes a terminal should draw.
func (t *TerminalConn) Read() ([]byte, error) {
	for {
		_, data, err := t.conn.Read(t.ctx)
		if err != nil {
			if websocket.CloseStatus(err) != -1 {
				return nil, io.EOF
			}
			return nil, err
		}
		if len(data) == 0 {
			continue
		}
		switch data[0] {
		case relayFrameExit:
			return nil, io.EOF
		case relayFramePing:
			continue
		case relayFrameHTTP:
			// Preview frames are not this viewer's business.
			continue
		case relayFrameData:
			if len(data) > 1 {
				return data[1:], nil
			}
		default:
			return data, nil
		}
	}
}

// Write sends keystrokes to the remote PTY.
func (t *TerminalConn) Write(p []byte) (int, error) {
	if len(p) == 0 {
		return 0, nil
	}
	frame := make([]byte, 1+len(p))
	frame[0] = relayFrameData
	copy(frame[1:], p)
	if err := t.send(frame); err != nil {
		return 0, err
	}
	return len(p), nil
}

// Resize asks the remote PTY to change size. Rows and columns are
// uint16 on the wire, so oversized panes clamp instead of wrapping.
func (t *TerminalConn) Resize(cols, rows int) error {
	cols = min(max(cols, 1), 0xffff)
	rows = min(max(rows, 1), 0xffff)
	frame := []byte{relayFrameResize, 0, 0, 0, 0}
	binary.BigEndian.PutUint16(frame[1:3], uint16(cols))
	binary.BigEndian.PutUint16(frame[3:5], uint16(rows))
	return t.send(frame)
}

func (t *TerminalConn) send(frame []byte) error {
	t.mu.Lock()
	defer t.mu.Unlock()
	ctx, cancel := context.WithTimeout(t.ctx, 10*time.Second)
	defer cancel()
	return t.conn.Write(ctx, websocket.MessageBinary, frame)
}

// Close ends the viewer side. The relay keeps the runner (and any
// running command) alive for a short while, so a dropped connection
// does not kill the shell.
func (t *TerminalConn) Close() error {
	t.mu.Lock()
	defer t.mu.Unlock()
	if t.conn == nil {
		return nil
	}
	err := t.conn.Close(websocket.StatusNormalClosure, "closed")
	t.conn = nil
	if err != nil && strings.Contains(err.Error(), "already") {
		return nil
	}
	return nil
}

// ProjectKey is the account's project identity for a repository:
// host/owner/name, lowercased, the shape the API validates. A workspace
// with no GitHub remote gets a stable local key.
func ProjectKey(repo Repo) string {
	if !repo.Known() || repo.Host == "" || repo.Owner == "" || repo.Name == "" {
		return "local/none/workspace"
	}
	return strings.ToLower(repo.Host + "/" + repo.Owner + "/" + repo.Name)
}
