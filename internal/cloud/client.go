// Package cloud is a client for the Deca Agent Jobs API.
//
// It mirrors the HTTP contract used by the runner in the public
// GenLabsAI/opencode-action-harness repo, which ships its scripts
// sealed: worker calls authenticate with the X-Worker-Token header,
// user calls authenticate with a Bearer token. The base URL and
// credentials always come from the environment
// (DECA_AGENT_API_BASE_URL, DECA_API_KEY, DECA_AGENT_WORKER_TOKEN) so
// secrets never land in files or logs.
package cloud

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/coder/websocket"
)

// DeviceHeader identifies the laptop that started a local run.
const DeviceHeader = "X-Star-Device-Id"

// Client talks to the Agent Jobs API rooted at baseURL, e.g.
// https://<genlabsapi-host> with paths under /deca-agents/v1/jobs.
type Client struct {
	baseURL    string
	httpClient *http.Client
	userToken  string
	workerTok  string
	deviceID   string

	// pricing caches per-model price lookups so a long cloud turn asks the
	// gateway once, not once per step.
	pricingMu sync.Mutex
	pricing   map[string]Pricing
}

// NewClient builds a client. Either token may be empty if that auth
// path is not needed.
func NewClient(baseURL, userToken, workerToken string) *Client {
	return &Client{
		baseURL:    strings.TrimRight(baseURL, "/"),
		httpClient: &http.Client{Timeout: 30 * time.Second},
		userToken:  userToken,
		workerTok:  workerToken,
	}
}

// WithDeviceID returns a copy of the client that sends the device header
// on hub control calls. Cloud runs do not set a device id.
func (c *Client) WithDeviceID(deviceID string) *Client {
	clone := &Client{
		baseURL:    c.baseURL,
		httpClient: c.httpClient,
		userToken:  c.userToken,
		workerTok:  c.workerTok,
		deviceID:   strings.TrimSpace(deviceID),
	}
	c.pricingMu.Lock()
	if c.pricing != nil {
		clone.pricing = make(map[string]Pricing, len(c.pricing))
		for model, price := range c.pricing {
			clone.pricing[model] = price
		}
	}
	c.pricingMu.Unlock()
	return clone
}

// do issues a request. apiKeyOverride, when non-empty, is used as the
// Bearer credential (e.g. a freshly enrolled model key) instead of the
// client's user token.
func (c *Client) do(ctx context.Context, method, path string, worker bool, payload any) ([]byte, int, error) {
	return c.doWith(ctx, method, path, worker, payload, "")
}

// doPublic issues a request with no user or worker credential.
func (c *Client) doPublic(ctx context.Context, method, path string, payload any) ([]byte, int, error) {
	return c.send(ctx, method, path, payload, "", false, true)
}

func (c *Client) doWith(ctx context.Context, method, path string, worker bool, payload any, apiKeyOverride string) ([]byte, int, error) {
	return c.send(ctx, method, path, payload, apiKeyOverride, worker, false)
}

// readRequestAttempts bounds retries for interactive reads. Reads ride out a
// short 503 with the normal backoff and Retry-After handling, then report the
// last answer promptly instead of keeping the screen waiting for minutes.
const readRequestAttempts = 5

// doOnce issues an interactive read with a bounded retry loop. Opening a
// thread or searching should ride out a short database 503 instead of
// failing on the first try, then report the last answer promptly.
func (c *Client) doOnce(ctx context.Context, method, path string, payload any) ([]byte, int, error) {
	return c.sendAttempts(ctx, method, path, payload, "", false, false, readRequestAttempts)
}

// Request retry policy. The user is usually away while a cloud turn
// runs, so a transient API or network failure must not end the turn:
// requests retry with exponential backoff for several minutes before
// surfacing the last answer.
const maxRequestAttempts = 16

// The delays are variables so tests can shrink them.
var (
	retryBaseDelay = time.Second
	retryMaxDelay  = 30 * time.Second
)

func (c *Client) send(ctx context.Context, method, path string, payload any, apiKeyOverride string, worker, public bool) ([]byte, int, error) {
	return c.sendAttempts(ctx, method, path, payload, apiKeyOverride, worker, public, maxRequestAttempts)
}

func (c *Client) sendAttempts(ctx context.Context, method, path string, payload any, apiKeyOverride string, worker, public bool, maxAttempts int) ([]byte, int, error) {
	var encoded []byte
	if payload != nil {
		data, err := json.Marshal(payload)
		if err != nil {
			return nil, 0, fmt.Errorf("Failed to encode request payload: %w", err)
		}
		encoded = data
	}

	delay := retryBaseDelay
	for attempt := 1; ; attempt++ {
		var body io.Reader
		if encoded != nil {
			// A fresh reader each attempt: a retried request must send
			// the same bytes, not an exhausted body.
			body = bytes.NewReader(encoded)
		}
		req, err := http.NewRequestWithContext(ctx, method, c.baseURL+path, body)
		if err != nil {
			return nil, 0, fmt.Errorf("Failed to build request: %w", err)
		}
		if payload != nil {
			req.Header.Set("Content-Type", "application/json")
		}
		// User auth is either a Bearer API key (DECA_API_KEY) or a Deca web
		// session id (from `star login`, or DECA_SESSION_ID) sent as the
		// sessionid cookie — the same two paths prod's terminal routes accept.
		if !worker {
			if sid := sessionID(); sid != "" {
				req.AddCookie(&http.Cookie{Name: "sessionid", Value: sid})
			}
		}
		req.Header.Set("User-Agent", "star-cloud-probe")
		if worker {
			if c.workerTok == "" {
				return nil, 0, fmt.Errorf("Worker token is required but not set (DECA_AGENT_WORKER_TOKEN)")
			}
			req.Header.Set("X-Worker-Token", c.workerTok)
		} else if !public {
			token := c.userToken
			if apiKeyOverride != "" {
				token = apiKeyOverride
			}
			hasCookie := sessionID() != ""
			if token == "" && !hasCookie {
				return nil, 0, fmt.Errorf("API key is required but not set (DECA_API_KEY, or sign in with `star login`)")
			}
			if token != "" {
				req.Header.Set("Authorization", "Bearer "+token)
			}
		}

		resp, err := c.httpClient.Do(req)
		if err != nil {
			if ctx.Err() != nil {
				return nil, 0, ctx.Err()
			}
			if attempt >= maxAttempts {
				return nil, 0, fmt.Errorf("Request failed after %d attempts: %w", attempt, err)
			}
			slog.Debug("Cloud request failed; retrying", "method", method, "path", path, "attempt", attempt, "error", err)
			if !sleepCtx(ctx, delay) {
				return nil, 0, ctx.Err()
			}
			delay = nextRequestDelay(delay)
			continue
		}

		respBody, readErr := io.ReadAll(io.LimitReader(resp.Body, 4<<20))
		status := resp.StatusCode
		header := resp.Header.Clone()
		_ = resp.Body.Close()
		if readErr != nil {
			if ctx.Err() != nil {
				return nil, status, ctx.Err()
			}
			if attempt >= maxAttempts {
				return nil, status, fmt.Errorf("Failed to read response after %d attempts: %w", attempt, readErr)
			}
			if !sleepCtx(ctx, delay) {
				return nil, status, ctx.Err()
			}
			delay = nextRequestDelay(delay)
			continue
		}

		if retryableStatus(status) && attempt < maxAttempts {
			wait := delay
			if after := retryAfter(header.Get("Retry-After")); after > wait {
				wait = after
			}
			// The API marks database 503s with retryable:true. Any 5xx is
			// retried here, and a Retry-After header (or body retryable flag)
			// extends the wait so the retry lands after the database is back.
			var retryBody struct {
				Retryable bool `json:"retryable"`
			}
			_ = json.Unmarshal(respBody, &retryBody)
			slog.Debug("Cloud API returned a retryable status", "method", method, "path", path, "status", status, "retryable", retryBody.Retryable, "attempt", attempt, "wait", wait)
			if !sleepCtx(ctx, wait) {
				return respBody, status, ctx.Err()
			}
			delay = nextRequestDelay(delay)
			continue
		}
		return respBody, status, nil
	}
}

// retryableStatus reports whether an HTTP status is worth retrying. A
// 4xx other than timeout/rate-limit is a client or auth problem that
// retrying cannot fix.
func retryableStatus(status int) bool {
	switch status {
	case http.StatusRequestTimeout, http.StatusTooEarly, http.StatusTooManyRequests:
		return true
	}
	return status >= 500 && status <= 599
}

func nextRequestDelay(d time.Duration) time.Duration {
	d *= 2
	if d > retryMaxDelay {
		return retryMaxDelay
	}
	return d
}

// retryAfter reads a Retry-After header in seconds or as an HTTP date. A
// value beyond the normal cap is clamped so one server header cannot
// stall a turn indefinitely.
func retryAfter(value string) time.Duration {
	value = strings.TrimSpace(value)
	if value == "" {
		return 0
	}
	if seconds, err := strconv.Atoi(value); err == nil && seconds > 0 {
		d := time.Duration(seconds) * time.Second
		if d > retryMaxDelay {
			return retryMaxDelay
		}
		return d
	}
	if when, err := http.ParseTime(value); err == nil {
		d := time.Until(when)
		if d <= 0 {
			return 0
		}
		if d > retryMaxDelay {
			return retryMaxDelay
		}
		return d
	}
	return 0
}

// Ping checks reachability and auth against the API and reports what the
// server says. /deca/v1/profile is the user route that answers 401 without
// a credential and returns the account with one, so `star cloud status`
// proves a real Star -> API round trip instead of hitting a public path.
func (c *Client) Ping(ctx context.Context) (string, error) {
	for _, path := range []string{"/deca/v1/profile", "/deca-agents/v1/jobs"} {
		body, status, err := c.do(ctx, http.MethodGet, path, false, nil)
		if err != nil {
			return "", err
		}
		if status < 500 {
			return fmt.Sprintf("GET %s -> HTTP %d: %s", path, status, truncate(string(body), 500)), nil
		}
	}
	return "", fmt.Errorf("API base did not answer on known paths")
}

// TerminalSession mirrors the prod terminal relay session create:
// POST /deca/v1/terminal/session with the user's Bearer key returns
// the session id plus the browser WS URL to watch it on.
func (c *Client) CreateTerminalSession(ctx context.Context) (sessionID, relayURL string, err error) {
	body, status, err := c.do(ctx, http.MethodPost, "/deca/v1/terminal/session", false, map[string]any{})
	if err != nil {
		return "", "", err
	}
	if status != http.StatusOK {
		return "", "", fmt.Errorf("Session create failed: HTTP %d: %s", status, truncate(string(body), 300))
	}
	var out struct {
		SessionID string `json:"session_id"`
		RelayURL  string `json:"relay_url"`
	}
	if err := json.Unmarshal(body, &out); err != nil {
		return "", "", fmt.Errorf("Failed to decode session response: %w", err)
	}
	if out.SessionID == "" || out.RelayURL == "" {
		return "", "", fmt.Errorf("Session create returned no session: %s", truncate(string(body), 300))
	}
	return out.SessionID, out.RelayURL, nil
}

// WatchTerminal attaches to a terminal relay browser URL and copies the
// agent's PTY bytes to out, like watching the prod relay's TV screen.
// The runner frames PTY output as a leading type byte (0x00 = data,
// 0x02 = exit, 0x03 = ping, mirroring the harness protocol); the type
// byte is stripped before writing. It returns when the relay closes the
// stream or ctx ends.
// CreateACPSession creates a cloud ACP agent session. It hits the ACP
// session route (POST /deca/v1/cloud/acp/session), which mirrors the
// terminal session flow but dispatches the ACP bridge workflow instead of
// the interactive PTY. On servers that predate the route it returns the
// 404 body as an error.
//
// chatSessionID is Star's stable chat session id — the same chat id the
// jobs API carries as chat_session_id on the classic runner path. The
// server forwards it as the workflow's state_key so the runner's stashed
// state is keyed by chat, not by turn; empty preserves the old anonymous
// call for servers and tools that do not track chats.
// ACPSessionInfo is the session-create response, including the
// short-lived memory token bound to one user and project key.
type ACPSessionInfo struct {
	SessionID        string `json:"session_id"`
	RelayURL         string `json:"relay_url"`
	Reused           bool   `json:"reused"`
	Detached         bool   `json:"detached"`
	MemoryToken      string `json:"memory_token"`
	MemoryExpiresAt  string `json:"memory_expires_at"`
	MemoryProjectKey string `json:"memory_project_key"`
}

func (c *Client) CreateACPSession(ctx context.Context, chatSessionID string) (sessionID, relayURL string, reused bool, err error) {
	info, err := c.CreateACPSessionWithInfo(ctx, chatSessionID, "")
	if err != nil {
		return "", "", false, err
	}
	return info.SessionID, info.RelayURL, info.Reused, nil
}

// ACPSessionTarget carries the optional detached-turn fields for session
// creation. Detached turns are recorded on the server and looked up by
// account thread, not by a laptop-local chat id.
type ACPSessionTarget struct {
	Detached bool
	ThreadID string
	RunID    string
	Model    string
	Provider string
}

// CreateACPSessionWithInfo creates a cloud ACP session and returns the
// memory token fields minted with it. projectKey is github.com/owner/name
// (lowercased) when the turn is repository-backed; empty limits the token
// to global notes.
func (c *Client) CreateACPSessionWithInfo(ctx context.Context, chatSessionID, projectKey string, targets ...ACPSessionTarget) (ACPSessionInfo, error) {
	payload := map[string]any{}
	if chatSessionID != "" {
		payload["chat_session_id"] = chatSessionID
	}
	if projectKey != "" {
		payload["project_key"] = projectKey
	}
	if len(targets) > 0 {
		target := targets[0]
		if target.Detached {
			payload["detached"] = true
		}
		if target.ThreadID != "" {
			payload["thread_id"] = target.ThreadID
		}
		if target.RunID != "" {
			payload["run_id"] = target.RunID
		}
		if target.Model != "" {
			payload["model"] = target.Model
		}
		if target.Provider != "" {
			payload["provider"] = target.Provider
		}
	}
	body, status, err := c.do(ctx, http.MethodPost, "/deca/v1/cloud/acp/session", false, payload)
	if err != nil {
		return ACPSessionInfo{}, err
	}
	if status != http.StatusOK {
		return ACPSessionInfo{}, fmt.Errorf("ACP session create failed: HTTP %d: %s", status, truncate(string(body), 300))
	}
	var out ACPSessionInfo
	if err := json.Unmarshal(body, &out); err != nil {
		return ACPSessionInfo{}, fmt.Errorf("Failed to decode ACP session response: %w", err)
	}
	if out.SessionID == "" || out.RelayURL == "" {
		return ACPSessionInfo{}, fmt.Errorf("ACP session create returned no session: %s", truncate(string(body), 300))
	}
	return out, nil
}

// DeleteSession terminates a cloud terminal/ACP relay session, which also
// cancels its GitHub Actions run. A missing session (404) counts as done.
func (c *Client) DeleteSession(ctx context.Context, cloudSessionID string) error {
	body, status, err := c.do(ctx, http.MethodDelete, "/deca/v1/terminal/session/"+cloudSessionID, false, nil)
	if err != nil {
		return err
	}
	if status == http.StatusNotFound {
		return nil
	}
	if status != http.StatusOK {
		return fmt.Errorf("Session delete failed: HTTP %d: %s", status, truncate(string(body), 200))
	}
	return nil
}

func (c *Client) WatchTerminal(ctx context.Context, relayURL string, out io.Writer) error {
	conn, resp, err := websocket.Dial(ctx, relayURL, nil)
	if err != nil {
		closeDialResponse(resp)
		return fmt.Errorf("Failed to connect to relay: %w", err)
	}
	defer conn.Close(websocket.StatusNormalClosure, "done")
	for {
		_, data, err := conn.Read(ctx)
		if err != nil {
			if websocket.CloseStatus(err) != -1 {
				return nil
			}
			return fmt.Errorf("Relay read failed: %w", err)
		}
		if len(data) == 0 {
			continue
		}
		payload := data
		if data[0] <= 0x03 {
			if data[0] == 0x02 {
				fmt.Fprintf(out, "\n[agent exited: code %d]\n", exitCodeOf(data))
				return nil
			}
			if data[0] == 0x03 {
				continue
			}
			payload = data[1:]
		}
		if _, err := out.Write(payload); err != nil {
			return err
		}
	}
}

// ACPModelConfig carries the inference access point Star sends over the relay
// so the cloud runner knows where to get inference from. The API key
// travels only in memory and over the relay frame; it is never logged.
type ACPModelConfig struct {
	Prompt  string
	Model   string
	BaseURL string
	APIKey  string
}

// rpcMsg is a minimal JSON-RPC 2.0 envelope for the ACP frames Star
// exchanges with the cloud agent.
type rpcMsg struct {
	JSONRPC string `json:"jsonrpc"`
	ID      any    `json:"id,omitempty"`
	Method  string `json:"method,omitempty"`
	Params  any    `json:"params,omitempty"`
	Result  any    `json:"result,omitempty"`
	Error   any    `json:"error,omitempty"`
	// Seq orders the viewer stream so a reconnect can ask for exactly the
	// frames it missed; Epoch changes when the runner process restarts and
	// its sequence numbering begins again.
	Seq   int64  `json:"seq,omitempty"`
	Epoch string `json:"epoch,omitempty"`
	// Type marks relay control frames (acp_ready, acp_resume, acp_gap).
	Type   string `json:"type,omitempty"`
	Oldest int64  `json:"oldest,omitempty"`
	Latest int64  `json:"latest,omitempty"`
}

// RunACPSession performs the cloud ACP leg over a relay browser URL:
// it sends the model config frame, runs initialize/session-new/prompt,
// and writes the agent's message text to out. It returns when the
// prompt result arrives or ctx ends.
func (c *Client) RunACPSession(ctx context.Context, relayURL string, cfg ACPModelConfig, out io.Writer) error {
	conn, resp, err := websocket.Dial(ctx, relayURL, nil)
	if err != nil {
		closeDialResponse(resp)
		return fmt.Errorf("Failed to connect to relay: %w", err)
	}
	defer conn.Close(websocket.StatusNormalClosure, "done")
	conn.SetReadLimit(relayReadLimit)

	// The relay kills a direction after ~1s with no frames (see the
	// _pump idle handling server-side), so keep this direction alive
	// with bare ping bytes while the model thinks. The runner ignores
	// non-JSON frames. Stops when the session returns.
	var wmu sync.Mutex
	done := make(chan struct{})
	defer close(done)
	go func() {
		t := time.NewTicker(500 * time.Millisecond)
		defer t.Stop()
		for {
			select {
			case <-done:
				return
			case <-t.C:
				wmu.Lock()
				_ = conn.Write(ctx, websocket.MessageBinary, []byte{0x03})
				wmu.Unlock()
			}
		}
	}()

	write := func(v any) error {
		data, err := json.Marshal(v)
		if err != nil {
			return err
		}
		wmu.Lock()
		defer wmu.Unlock()
		return conn.Write(ctx, websocket.MessageText, data)
	}

	// The config frame is relay-protocol, not ACP: it tells the cloud
	// side which model endpoint and key to use for inference.
	if err := write(map[string]any{
		"type":     "acp_init",
		"prompt":   cfg.Prompt,
		"model":    cfg.Model,
		"base_url": cfg.BaseURL,
		"api_key":  cfg.APIKey,
	}); err != nil {
		return fmt.Errorf("Failed to send session config: %w", err)
	}

	if err := write(rpcMsg{
		JSONRPC: "2.0", ID: 1, Method: "initialize",
		Params: map[string]any{"protocolVersion": 1},
	}); err != nil {
		return err
	}

	read := func() (rpcMsg, error) {
		for {
			_, data, err := conn.Read(ctx)
			if err != nil {
				return rpcMsg{}, err
			}
			if len(data) == 0 {
				continue
			}
			// PTY-style framing like the harness runner uses: 0x00 is
			// data, 0x02 is the runner exiting.
			if data[0] == 0x02 {
				return rpcMsg{JSONRPC: "2.0", Method: "exit"}, nil
			}
			if data[0] <= 0x03 {
				data = data[1:]
			}
			if len(data) == 0 {
				continue
			}
			var msg rpcMsg
			if err := json.Unmarshal(data, &msg); err != nil {
				return rpcMsg{}, fmt.Errorf("Failed to decode ACP frame: %w", err)
			}
			return msg, nil
		}
	}

	waitID := func(id int) (rpcMsg, error) {
		for {
			msg, err := read()
			if err != nil {
				return msg, err
			}
			if msg.Method != "" {
				if text := agentChunkText(msg); text != "" {
					fmt.Fprint(out, text)
				}
				continue
			}
			if fmt.Sprint(msg.ID) == fmt.Sprint(id) {
				return msg, nil
			}
		}
	}

	if _, err := waitID(1); err != nil {
		return fmt.Errorf("ACP initialize failed: %w", err)
	}
	if err := write(rpcMsg{
		JSONRPC: "2.0", ID: 2, Method: "session/new",
		Params: map[string]any{"cwd": "/tmp", "mcpServers": []any{}},
	}); err != nil {
		return err
	}
	newResp, err := waitID(2)
	if err != nil {
		return fmt.Errorf("ACP session/new failed: %w", err)
	}
	sessionID := "cloud-1"
	if m, ok := newResp.Result.(map[string]any); ok {
		if s, ok := m["sessionId"].(string); ok && s != "" {
			sessionID = s
		}
	}
	if err := write(rpcMsg{
		JSONRPC: "2.0", ID: 3, Method: "session/prompt",
		Params: map[string]any{
			"sessionId": sessionID,
			"prompt":    []any{map[string]any{"type": "text", "text": cfg.Prompt}},
		},
	}); err != nil {
		return err
	}
	for {
		msg, err := read()
		if err != nil {
			return err
		}
		if msg.Method == "exit" {
			fmt.Fprintln(out)
			return nil
		}
		if msg.Method == "session/update" {
			if text := agentChunkText(msg); text != "" {
				fmt.Fprint(out, text)
			}
			continue
		}
		if msg.Method == "" && fmt.Sprint(msg.ID) == "3" {
			fmt.Fprintln(out)
			return nil
		}
	}
}

// agentChunkText extracts streamed agent text from a session/update frame.
func agentChunkText(msg rpcMsg) string {
	params, ok := msg.Params.(map[string]any)
	if !ok {
		return ""
	}
	update, ok := params["update"].(map[string]any)
	if !ok {
		return ""
	}
	if update["sessionUpdate"] != "agent_message_chunk" {
		return ""
	}
	content, ok := update["content"].(map[string]any)
	if !ok {
		return ""
	}
	text, _ := content["text"].(string)
	return text
}

func exitCodeOf(frame []byte) int {
	if len(frame) > 1 {
		return int(frame[1])
	}
	return 0
}

// Enroll mints a Deca opencode API key through the documented device
// enrollment endpoint. The key is returned to the caller only; it is
// never written to disk or logged.
func (c *Client) Enroll(ctx context.Context, signals map[string]string) (string, error) {
	// Enrollment is unauthenticated by design (device signal matching),
	// so it must not require a user credential.
	body, status, err := c.doPublic(ctx, http.MethodPost, "/deca/v1/opencode/enroll", map[string]any{"signals": signals})
	if err != nil {
		return "", err
	}
	if status != http.StatusOK {
		return "", fmt.Errorf("Enrollment failed: HTTP %d: %s", status, truncate(string(body), 300))
	}
	var out struct {
		APIKey string `json:"api_key"`
	}
	if err := json.Unmarshal(body, &out); err != nil {
		return "", fmt.Errorf("Failed to decode enrollment response: %w", err)
	}
	if out.APIKey == "" {
		return "", fmt.Errorf("Enrollment returned no key")
	}
	return out.APIKey, nil
}

// ChatCompletion sends one prompt to the Deca model gateway and returns
// the assistant text.
func (c *Client) ChatCompletion(ctx context.Context, apiKey, model, prompt string) (string, error) {
	body, status, err := c.doWith(ctx, http.MethodPost, "/deca/v1/chat/completions", false, map[string]any{
		"model":      model,
		"messages":   []any{map[string]any{"role": "user", "content": prompt}},
		"max_tokens": 256,
		"stream":     false,
	}, apiKey)
	if err != nil {
		return "", err
	}
	if status != http.StatusOK {
		return "", fmt.Errorf("Completion failed: HTTP %d: %s", status, truncate(string(body), 300))
	}
	var out struct {
		Choices []struct {
			Message struct {
				Content string `json:"content"`
			} `json:"message"`
		} `json:"choices"`
	}
	if err := json.Unmarshal(body, &out); err != nil {
		return "", fmt.Errorf("Failed to decode completion: %w", err)
	}
	if len(out.Choices) == 0 {
		return "", fmt.Errorf("Completion returned no choices")
	}
	return out.Choices[0].Message.Content, nil
}

// JobStatus fetches one job as the worker would (X-Worker-Token).
func (c *Client) JobStatus(ctx context.Context, jobID string) (string, error) {
	body, status, err := c.do(ctx, http.MethodGet, "/deca-agents/v1/jobs/"+jobID, true, nil)
	if err != nil {
		return "", err
	}
	return fmt.Sprintf("HTTP %d: %s", status, truncate(string(body), 1000)), nil
}

// PatchStatus mirrors runner.py patch_status.
func (c *Client) PatchStatus(ctx context.Context, jobID, status string) (int, error) {
	_, code, err := c.do(ctx, http.MethodPatch, "/deca-agents/v1/jobs/"+jobID, true, map[string]any{"status": status})
	return code, err
}

// PostEvents mirrors runner.py flush_events.
func (c *Client) PostEvents(ctx context.Context, jobID string, events []any) (int, error) {
	_, code, err := c.do(ctx, http.MethodPost, "/deca-agents/v1/jobs/"+jobID+"/events", true, map[string]any{"events": events})
	return code, err
}

func truncate(s string, n int) string {
	if len(s) <= n {
		return s
	}
	return s[:n] + "..."
}

// closeDialResponse releases the HTTP response a failed websocket dial
// returned. A successful dial hands back a response the library has already
// closed.
func closeDialResponse(resp *http.Response) {
	if resp != nil && resp.Body != nil {
		_ = resp.Body.Close()
	}
}
