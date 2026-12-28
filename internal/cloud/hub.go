package cloud

// The cloud thread hub (GenLabsAPI) lets any client with permission watch and
// drive the same live ACP run: state, queued prompts and a pending question
// come from the thread routes, and the SSE stream replays missed frames by
// cursor when a client reconnects.

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"sort"
	"strings"
	"time"
)

// HubState is one thread's or run's live state from the hub.
type HubState struct {
	ThreadID          string            `json:"thread_id"`
	RunID             string            `json:"run_id"`
	SessionID         any               `json:"session_id"`
	State             string            `json:"state"`
	RunState          any               `json:"run_state"`
	Live              bool              `json:"live"`
	Attached          bool              `json:"attached"`
	PendingQuestion   json.RawMessage   `json:"pending_question"`
	LastQuestion      json.RawMessage   `json:"last_question"`
	QueuedPrompts     []HubQueuedPrompt `json:"queued_prompts"`
	SteeringSupported bool              `json:"steering_supported"`
	ACPSessionID      string            `json:"acp_session_id"`
	FailureReason     string            `json:"failure_reason"`
	Thread            *HubThread        `json:"thread"`
	Role              string            `json:"role,omitempty"`
	Run               *HubRun           `json:"run"`
}

// HubThread is the thread part of a state reply.
type HubThread struct {
	ID          string `json:"id"`
	ProjectKey  string `json:"project_key"`
	Source      string `json:"source"`
	Title       string `json:"title"`
	State       string `json:"state"`
	UpdatedAt   string `json:"updated_at"`
	LastEventAt string `json:"last_event_at"`
	Role        string `json:"role,omitempty"`
}

// HubRun is the run part of a state reply. Local is true for a run on a
// laptop; DeviceID names the laptop that started it and is the only one
// the account lets control it (GenLabsAI/star#52).
type HubRun struct {
	ID        string `json:"id"`
	ThreadID  string `json:"thread_id"`
	Machine   string `json:"machine"`
	Model     string `json:"model"`
	State     string `json:"state"`
	StartedAt string `json:"started_at"`
	EndedAt   string `json:"ended_at"`
	DeviceID  string `json:"device_id,omitempty"`
	Local     bool   `json:"local,omitempty"`
}

// HubQueuedPrompt is one prompt waiting behind the active run.
type HubQueuedPrompt struct {
	ID        string   `json:"id"`
	Text      string   `json:"text"`
	RunID     string   `json:"run_id"`
	CreatedAt string   `json:"created_at"`
	Actor     HubActor `json:"actor"`
}

// HubActor says who did an action, in the hub's own words.
type HubActor struct {
	UserID     string `json:"user_id"`
	Key        string `json:"key"`
	Credential string `json:"credential"`
}

// Label names the actor in a short plain string.
func (a HubActor) Label() string {
	if a.UserID != "" {
		return a.UserID
	}
	if a.Key != "" {
		return "key " + a.Key
	}
	return ""
}

// HubActionEvent is the action record the hub appends when a client acts.
type HubActionEvent struct {
	Kind    string         `json:"kind"`
	Payload map[string]any `json:"payload"`
}

// HubActionResult is what prompt, answer and cancel return.
type HubActionResult struct {
	OK              bool              `json:"ok"`
	PromptID        string            `json:"prompt_id"`
	QueuePosition   int               `json:"queue_position"`
	Queued          bool              `json:"queued"`
	QueuedPrompts   []HubQueuedPrompt `json:"queued_prompts"`
	Reason          string            `json:"reason"`
	RunID           string            `json:"run_id"`
	Sent            bool              `json:"sent"`
	State           any               `json:"state"`
	Delivered       bool              `json:"delivered"`
	Dropped         int               `json:"dropped_queued_prompts"`
	PendingQuestion json.RawMessage   `json:"pending_question"`
	Event           *HubActionEvent   `json:"event"`
	Raw             json.RawMessage   `json:"-"`
}

// HubQuestion is a pending question in a shape the UI can draw, kept
// tolerant of the exact hub payload: permission requests and elicitations
// both flatten to a prompt, an id and a list of options.
type HubQuestion struct {
	ID      string              `json:"id"`
	Method  string              `json:"method"`
	Prompt  string              `json:"prompt"`
	Title   string              `json:"title"`
	Options []HubQuestionOption `json:"options"`
	Raw     json.RawMessage     `json:"raw,omitempty"`
}

// HubQuestionOption is one choice on a pending question.
type HubQuestionOption struct {
	ID          string `json:"id"`
	Label       string `json:"label"`
	Description string `json:"description"`
	Kind        string `json:"kind"`
}

// HubHTTPError is a non-success hub reply with a clear message.
type HubHTTPError struct {
	Status    int
	Code      string
	Message   string
	Retryable bool
	Hint      string
	Body      string
}

func (e *HubHTTPError) Error() string {
	if e.Status == http.StatusPaymentRequired || NoCreditsText(e.Code+" "+e.Message+" "+e.Body) {
		return NoCreditsMessage
	}
	base := fmt.Sprintf("HTTP %d", e.Status)
	switch e.Status {
	case http.StatusUnauthorized:
		base = "Sign in to use cloud threads (HTTP 401)"
	case http.StatusForbidden:
		base = "This account cannot act on that cloud thread (HTTP 403)"
	case http.StatusNotFound:
		base = "The API has no such cloud thread or run (HTTP 404)"
	case http.StatusNotImplemented:
		base = "This cloud runner does not support that action (HTTP 501)"
	case http.StatusServiceUnavailable:
		base = "The API is busy right now (HTTP 503)"
	case http.StatusConflict:
		if e.Code == "no_pending_question" {
			return "No question is waiting on that cloud thread."
		}
	}
	if e.Message != "" {
		base += ": " + e.Message
	} else if e.Body != "" {
		base += ": " + truncate(strings.TrimSpace(e.Body), 200)
	}
	if e.Status == http.StatusServiceUnavailable || (e.Retryable && e.Status >= 500) {
		base = strings.TrimRight(base, ". ") + ". Please try again in a moment."
	}
	return base
}

func hubError(status int, body []byte) error {
	e := &HubHTTPError{Status: status, Body: string(body)}
	var decoded struct {
		Code      string `json:"code"`
		Error     string `json:"error"`
		Retryable bool   `json:"retryable"`
		Hint      string `json:"hint"`
	}
	if json.Unmarshal(body, &decoded) == nil {
		e.Code = decoded.Code
		e.Message = decoded.Error
		e.Retryable = decoded.Retryable
		e.Hint = decoded.Hint
	}
	return e
}

// hubReadMaxAttempts bounds retries for idempotent hub reads. The short
// delays keep interactive screens responsive while riding out a 503.
const hubReadMaxAttempts = 5

// hubDo issues one short hub request without retrying writes. A prompt,
// answer or cancel is reported to the user if it fails, never sent twice.
func (c *Client) hubDo(ctx context.Context, method, path string, query url.Values, payload any) ([]byte, int, error) {
	return c.hubDoAttempts(ctx, method, path, query, payload, 1)
}

// hubRead issues a read with retries on 5xx and network errors.
func (c *Client) hubRead(ctx context.Context, method, path string, query url.Values) ([]byte, int, error) {
	return c.hubDoAttempts(ctx, method, path, query, nil, hubReadMaxAttempts)
}

func (c *Client) hubDoAttempts(ctx context.Context, method, path string, query url.Values, payload any, maxAttempts int) ([]byte, int, error) {
	var encoded []byte
	if payload != nil {
		data, err := json.Marshal(payload)
		if err != nil {
			return nil, 0, fmt.Errorf("Failed to encode the hub request: %w", err)
		}
		encoded = data
	}
	target := c.baseURL + path
	if len(query) > 0 {
		target += "?" + query.Encode()
	}
	if c.userToken == "" && sessionID() == "" {
		return nil, 0, errors.New("Cloud threads need a GenLabs sign-in: run `star login`, or set DECA_API_KEY")
	}
	delay := retryBaseDelay
	for attempt := 1; ; attempt++ {
		var body io.Reader
		if encoded != nil {
			body = bytes.NewReader(encoded)
		}
		req, err := http.NewRequestWithContext(ctx, method, target, body)
		if err != nil {
			return nil, 0, fmt.Errorf("Failed to build the hub request: %w", err)
		}
		if payload != nil {
			req.Header.Set("Content-Type", "application/json")
		}
		req.Header.Set("Accept", "application/json")
		req.Header.Set("User-Agent", "star")
		if c.deviceID != "" {
			req.Header.Set(DeviceHeader, c.deviceID)
		}
		if sid := sessionID(); sid != "" {
			req.AddCookie(&http.Cookie{Name: "sessionid", Value: sid})
		}
		if c.userToken != "" {
			req.Header.Set("Authorization", "Bearer "+c.userToken)
		}
		callCtx, cancel := context.WithTimeout(ctx, 20*time.Second)
		req = req.WithContext(callCtx)
		resp, err := c.httpClient.Do(req)
		if err != nil {
			cancel()
			if ctx.Err() != nil {
				return nil, 0, ctx.Err()
			}
			if attempt >= maxAttempts {
				return nil, 0, fmt.Errorf("Hub request failed: %w", err)
			}
			if !sleepCtx(ctx, delay) {
				return nil, 0, ctx.Err()
			}
			delay = nextRequestDelay(delay)
			continue
		}
		data, readErr := io.ReadAll(io.LimitReader(resp.Body, 4<<20))
		status := resp.StatusCode
		header := resp.Header.Clone()
		_ = resp.Body.Close()
		cancel()
		if readErr != nil {
			if ctx.Err() != nil {
				return nil, status, ctx.Err()
			}
			if attempt >= maxAttempts {
				return nil, status, fmt.Errorf("Failed to read the hub reply: %w", readErr)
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
			if !sleepCtx(ctx, wait) {
				return data, status, ctx.Err()
			}
			delay = nextRequestDelay(delay)
			continue
		}
		return data, status, nil
	}
}

// HubThreadState reads the live state of one thread.
func (c *Client) HubThreadState(ctx context.Context, threadID string) (HubState, error) {
	body, status, err := c.hubRead(ctx, http.MethodGet, "/deca/v1/threads/"+url.PathEscape(threadID)+"/state", nil)
	if err != nil {
		return HubState{}, err
	}
	if status != http.StatusOK {
		return HubState{}, hubError(status, body)
	}
	var state HubState
	if err := json.Unmarshal(body, &state); err != nil {
		return HubState{}, fmt.Errorf("Failed to decode the thread state: %w", err)
	}
	return state, nil
}

// HubRunState reads the live state of one run.
func (c *Client) HubRunState(ctx context.Context, runID string) (HubState, error) {
	body, status, err := c.hubRead(ctx, http.MethodGet, "/deca/v1/runs/"+url.PathEscape(runID), nil)
	if err != nil {
		return HubState{}, err
	}
	if status != http.StatusOK {
		return HubState{}, hubError(status, body)
	}
	var state HubState
	if err := json.Unmarshal(body, &state); err != nil {
		return HubState{}, fmt.Errorf("Failed to decode the run state: %w", err)
	}
	return state, nil
}

// HubQuestionInfo is the question route's reply.
type HubQuestionInfo struct {
	ThreadID        string          `json:"thread_id"`
	RunID           any             `json:"run_id"`
	State           string          `json:"state"`
	Answered        bool            `json:"answered"`
	Question        json.RawMessage `json:"question"`
	PendingQuestion json.RawMessage `json:"pending_question"`
	LastQuestion    json.RawMessage `json:"last_question"`
	HowToAnswer     *struct {
		Method string `json:"method"`
		Path   string `json:"path"`
	} `json:"how_to_answer"`
}

// HubGetQuestion reads the pending question, the last answer and the answer
// format for one thread.
func (c *Client) HubGetQuestion(ctx context.Context, threadID string) (HubQuestionInfo, error) {
	body, status, err := c.hubRead(ctx, http.MethodGet, "/deca/v1/threads/"+url.PathEscape(threadID)+"/question", nil)
	if err != nil {
		return HubQuestionInfo{}, err
	}
	if status != http.StatusOK {
		return HubQuestionInfo{}, hubError(status, body)
	}
	var info HubQuestionInfo
	if err := json.Unmarshal(body, &info); err != nil {
		return HubQuestionInfo{}, fmt.Errorf("Failed to decode the question reply: %w", err)
	}
	return info, nil
}

// Pending reports the question object the reply carries. A null
// pending_question means the hub has no pending question, even when the
// question field still carries the last answered one. Older replies that
// omit pending_question fall back to an unanswered question field.
func (q HubQuestionInfo) Pending() json.RawMessage {
	trimmed := bytes.TrimSpace(q.PendingQuestion)
	if len(trimmed) > 0 {
		if string(trimmed) == "null" {
			return nil
		}
		return trimmed
	}
	trimmed = bytes.TrimSpace(q.Question)
	if len(trimmed) == 0 || string(trimmed) == "null" {
		return nil
	}
	var probe struct {
		Answered *bool `json:"answered"`
	}
	if json.Unmarshal(trimmed, &probe) == nil && probe.Answered != nil && *probe.Answered {
		return nil
	}
	return trimmed
}

func decodeHubResult(body []byte, status int, checkOK bool) (HubActionResult, error) {
	var res HubActionResult
	if err := json.Unmarshal(body, &res); err != nil {
		if status >= 200 && status < 300 {
			return res, fmt.Errorf("Failed to decode the hub reply: %w", err)
		}
		return res, hubError(status, body)
	}
	res.Raw = append(json.RawMessage(nil), body...)
	if status < 200 || status >= 300 {
		return res, hubErrorWithCode(status, body, res.OK)
	}
	if checkOK && !res.OK {
		msg := res.Reason
		if msg == "no_pending_question" {
			return res, &HubHTTPError{Status: http.StatusConflict, Code: msg}
		}
		if msg == "" {
			msg = "the hub refused the action"
		}
		return res, fmt.Errorf("The hub did not accept that action: %s", msg)
	}
	return res, nil
}

func hubErrorWithCode(status int, body []byte, _ bool) error {
	e := hubError(status, body)
	return e
}

// HubPrompt sends a prompt to a thread. The hub queues it with attribution
// when a run is active or the thread is offline.
func (c *Client) HubPrompt(ctx context.Context, threadID, prompt string) (HubActionResult, error) {
	if strings.TrimSpace(prompt) == "" {
		return HubActionResult{}, errors.New("A prompt cannot be empty.")
	}
	body, status, err := c.hubDo(ctx, http.MethodPost, "/deca/v1/threads/"+url.PathEscape(threadID)+"/prompt", nil, map[string]any{"prompt": prompt})
	if err != nil {
		return HubActionResult{}, err
	}
	return decodeHubResult(body, status, true)
}

// HubAnswer sends an answer to the pending question on a thread. The run
// route is used when the run is known, the thread route otherwise.
func (c *Client) HubAnswer(ctx context.Context, threadID, runID string, answer map[string]any) (HubActionResult, error) {
	path := "/deca/v1/threads/" + url.PathEscape(threadID) + "/answer"
	if runID != "" {
		path = "/deca/v1/runs/" + url.PathEscape(runID) + "/answer"
	}
	body, status, err := c.hubDo(ctx, http.MethodPost, path, nil, answer)
	if err != nil {
		return HubActionResult{}, err
	}
	return decodeHubResult(body, status, true)
}

// HubCancel stops the active run of a thread.
func (c *Client) HubCancel(ctx context.Context, threadID string) (HubActionResult, error) {
	body, status, err := c.hubDo(ctx, http.MethodPost, "/deca/v1/threads/"+url.PathEscape(threadID)+"/cancel", nil, map[string]any{})
	if err != nil {
		return HubActionResult{}, err
	}
	return decodeHubResult(body, status, true)
}

// HubSteer sends a steering message to the active run. It only works when
// the runner advertises steering support; otherwise the hub answers 501.
func (c *Client) HubSteer(ctx context.Context, threadID, text string) (HubActionResult, error) {
	if strings.TrimSpace(text) == "" {
		return HubActionResult{}, errors.New("A steering message cannot be empty.")
	}
	body, status, err := c.hubDo(ctx, http.MethodPost, "/deca/v1/threads/"+url.PathEscape(threadID)+"/steer", nil, map[string]any{"prompt": text})
	if err != nil {
		return HubActionResult{}, err
	}
	return decodeHubResult(body, status, true)
}

// HubStreamEvent is one Server-Sent Event frame.
type HubStreamEvent struct {
	ID    string
	Event string
	Data  json.RawMessage
}

// HubStream is a reconnecting SSE reader for a thread or run stream. It
// remembers the last event id and sends it as cursor and Last-Event-ID on
// every reconnect, so a drop loses no events.
type HubStream struct {
	client   *Client
	path     string
	cursor   string
	resp     *http.Response
	scanner  *bufio.Scanner
	done     bool
	lastErr  error
	retryGap time.Duration
	// afterEnd pauses briefly before reconnecting after the hub closed a
	// stream with an "end" frame, so a thread with no live run is not
	// polled in a tight loop while the view stays open.
	afterEnd bool
}

// NewHubStream opens a stream position for one thread (runID empty) or one
// run. Call Next to read frames.
func (c *Client) NewHubStream(threadID, runID string) *HubStream {
	path := "/deca/v1/threads/" + url.PathEscape(threadID) + "/stream"
	if runID != "" {
		path = "/deca/v1/runs/" + url.PathEscape(runID) + "/stream"
	}
	return &HubStream{client: c, path: path, retryGap: 250 * time.Millisecond}
}

// Cursor returns the last event id applied, for logs and proof.
func (s *HubStream) Cursor() string { return s.cursor }

// Close releases the current connection.
func (s *HubStream) Close() {
	s.done = true
	if s.resp != nil && s.resp.Body != nil {
		_ = s.resp.Body.Close()
	}
	s.resp = nil
	s.scanner = nil
}

func (s *HubStream) connect(ctx context.Context) error {
	query := url.Values{}
	if s.cursor != "" {
		query.Set("cursor", s.cursor)
	}
	target := s.client.baseURL + s.path
	if len(query) > 0 {
		target += "?" + query.Encode()
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, target, nil)
	if err != nil {
		return err
	}
	req.Header.Set("Accept", "text/event-stream")
	req.Header.Set("Cache-Control", "no-cache")
	req.Header.Set("User-Agent", "star")
	if s.cursor != "" {
		req.Header.Set("Last-Event-ID", s.cursor)
	}
	if sid := sessionID(); sid != "" {
		req.AddCookie(&http.Cookie{Name: "sessionid", Value: sid})
	}
	if s.client.userToken != "" {
		req.Header.Set("Authorization", "Bearer "+s.client.userToken)
	}
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		return fmt.Errorf("Could not open the cloud stream: %w", err)
	}
	if resp.StatusCode != http.StatusOK {
		body, _ := io.ReadAll(io.LimitReader(resp.Body, 64<<10))
		_ = resp.Body.Close()
		return hubError(resp.StatusCode, body)
	}
	s.resp = resp
	sc := bufio.NewScanner(resp.Body)
	sc.Buffer(make([]byte, 64<<10), 4<<20)
	s.scanner = sc
	return nil
}

// Next returns the next SSE event. On a dropped connection it reconnects
// with the saved cursor until ctx ends or Close is called.
func (s *HubStream) Next(ctx context.Context) (HubStreamEvent, error) {
	var ev HubStreamEvent
	var data []string
	flush := func() (HubStreamEvent, bool) {
		if len(data) == 0 {
			ev = HubStreamEvent{}
			data = nil
			return HubStreamEvent{}, false
		}
		ev.Data = json.RawMessage(strings.Join(data, "\n"))
		if ev.ID != "" {
			s.cursor = ev.ID
		}
		s.afterEnd = ev.Event == "end"
		data = nil
		return ev, true
	}
	for {
		if s.done {
			return HubStreamEvent{}, io.EOF
		}
		if s.scanner == nil {
			if s.afterEnd {
				s.afterEnd = false
				t := time.NewTimer(s.retryGap)
				select {
				case <-t.C:
				case <-ctx.Done():
					t.Stop()
					return HubStreamEvent{}, ctx.Err()
				}
			}
			if err := s.connect(ctx); err != nil {
				if ctx.Err() != nil {
					return HubStreamEvent{}, ctx.Err()
				}
				var httpErr *HubHTTPError
				if errors.As(err, &httpErr) && httpErr.Status < 500 {
					// A refused route or sign-in will not fix itself.
					s.done = true
					return HubStreamEvent{}, err
				}
				s.lastErr = err
				t := time.NewTimer(s.retryGap)
				select {
				case <-t.C:
				case <-ctx.Done():
					t.Stop()
					return HubStreamEvent{}, ctx.Err()
				}
				if s.retryGap < 2*time.Second {
					s.retryGap *= 2
				}
				continue
			}
			s.retryGap = 250 * time.Millisecond
		}
		line, err := s.scanLine()
		if err != nil {
			s.drop()
			if s.done || ctx.Err() != nil {
				return HubStreamEvent{}, io.EOF
			}
			continue
		}
		if line == "" {
			if out, ok := flush(); ok {
				return out, nil
			}
			ev = HubStreamEvent{}
			continue
		}
		if strings.HasPrefix(line, ":") {
			continue
		}
		field, value, _ := strings.Cut(line, ":")
		value = strings.TrimPrefix(value, " ")
		switch field {
		case "id":
			ev.ID = value
		case "event":
			ev.Event = value
		case "data":
			data = append(data, value)
		}
	}
}

func (s *HubStream) scanLine() (string, error) {
	if s.scanner.Scan() {
		return s.scanner.Text(), nil
	}
	if err := s.scanner.Err(); err != nil {
		return "", err
	}
	return "", io.EOF
}

func (s *HubStream) drop() {
	if s.resp != nil && s.resp.Body != nil {
		_ = s.resp.Body.Close()
	}
	s.resp = nil
	s.scanner = nil
}

// ParseHubState decodes the state payload a stream state event carries.
func ParseHubState(data json.RawMessage) (HubState, bool) {
	if len(bytes.TrimSpace(data)) == 0 {
		return HubState{}, false
	}
	var probe map[string]json.RawMessage
	if json.Unmarshal(data, &probe) != nil {
		return HubState{}, false
	}
	if _, ok := probe["state"]; !ok {
		return HubState{}, false
	}
	if _, ok := probe["pending_question"]; !ok {
		if _, ok := probe["thread_id"]; !ok {
			return HubState{}, false
		}
	}
	var state HubState
	if err := json.Unmarshal(data, &state); err != nil {
		return HubState{}, false
	}
	return state, true
}

// ParseHubQuestion flattens a pending question payload into a drawable
// question. It accepts the ACP permission request and elicitation shapes
// the hub relays, with the question id in either the outer envelope or the
// ACP frame.
func ParseHubQuestion(raw json.RawMessage) *HubQuestion {
	trimmed := bytes.TrimSpace(raw)
	if len(trimmed) == 0 || string(trimmed) == "null" {
		return nil
	}
	var root any
	if err := json.Unmarshal(trimmed, &root); err != nil {
		return nil
	}
	q := &HubQuestion{Raw: append(json.RawMessage(nil), trimmed...)}
	if s, ok := root.(string); ok {
		q.Prompt = s
		return q
	}
	obj, ok := root.(map[string]any)
	if !ok {
		return nil
	}
	// Prefer top-level ACP fields; fall back into a nested request/question.
	merged := map[string]any{}
	for k, v := range obj {
		merged[k] = v
	}
	for _, key := range []string{"question", "request", "pending", "frame", "params"} {
		if nested, ok := obj[key].(map[string]any); ok {
			for k, v := range nested {
				if _, exists := merged[k]; !exists {
					merged[k] = v
				}
			}
			// Keep params for method-specific parsing below.
			if key == "params" {
				merged["params"] = nested
			}
		}
	}
	q.ID = firstString(merged, "question_id", "questionId", "id")
	q.Method = firstString(merged, "method", "type", "kind")
	if q.Method == "" {
		if params, ok := merged["params"].(map[string]any); ok {
			q.Method = firstString(params, "method")
		}
	}
	q.Prompt = firstString(merged, "prompt", "message", "text", "question", "title")
	q.Title = firstString(merged, "title", "label")
	// ACP notification nests the prompt under params, or inside toolCall.
	params, _ := merged["params"].(map[string]any)
	if params != nil {
		if p := firstString(params, "prompt", "message", "text", "question"); p != "" {
			q.Prompt = p
		}
		if p := firstString(params, "title", "label"); p != "" && q.Title == "" {
			q.Title = p
		}
		if tc, ok := params["toolCall"].(map[string]any); ok {
			if p := firstString(tc, "title", "name", "content"); p != "" {
				if q.Prompt == "" {
					q.Prompt = p
				}
				if q.Title == "" {
					q.Title = p
				}
			}
		}
	}
	// Collect option lists from anywhere plausible: ACP options, choices,
	// or an elicitation schema's enum properties.
	q.Options = collectHubOptions(merged, params)
	if q.Prompt == "" {
		if schema := findRequestedSchema(merged, params); schema != nil {
			q.Prompt = firstString(schema, "title", "description")
		}
	}
	if q.Prompt == "" && len(q.Options) > 0 {
		q.Prompt = "Allow this action?"
	}
	if q.Prompt == "" && q.Method != "" {
		q.Prompt = "The cloud agent is waiting for your answer."
	}
	if q.Method == "" && len(q.Options) > 0 {
		q.Method = "session/request_permission"
	}
	return q
}

func firstString(m map[string]any, keys ...string) string {
	for _, key := range keys {
		if v, ok := m[key]; ok {
			switch s := v.(type) {
			case string:
				if strings.TrimSpace(s) != "" {
					return s
				}
			case map[string]any:
				if t := firstString(s, "text", "value"); t != "" {
					return t
				}
			}
		}
	}
	return ""
}

func gatherMaps(roots ...map[string]any) []map[string]any {
	var out []map[string]any
	var walk func(any, int)
	walk = func(v any, depth int) {
		if depth > 5 {
			return
		}
		switch t := v.(type) {
		case map[string]any:
			out = append(out, t)
			keys := make([]string, 0, len(t))
			for k := range t {
				keys = append(keys, k)
			}
			sort.Strings(keys)
			for _, k := range keys {
				walk(t[k], depth+1)
			}
		case []any:
			for _, item := range t {
				walk(item, depth+1)
			}
		}
	}
	for _, root := range roots {
		if root != nil {
			walk(root, 0)
		}
	}
	return out
}

func collectHubOptions(roots ...map[string]any) []HubQuestionOption {
	var out []HubQuestionOption
	seen := map[string]bool{}
	add := func(o HubQuestionOption) {
		if o.Label == "" {
			o.Label = o.ID
		}
		if o.ID == "" {
			o.ID = o.Label
		}
		if o.Label == "" || seen[o.ID+"|"+o.Label] {
			return
		}
		seen[o.ID+"|"+o.Label] = true
		out = append(out, o)
	}
	parseList := func(list []any) {
		for _, item := range list {
			m, ok := item.(map[string]any)
			if !ok {
				if s, ok := item.(string); ok && s != "" {
					add(HubQuestionOption{ID: s, Label: s})
				}
				continue
			}
			id := firstString(m, "option_id", "optionId", "id", "value", "const")
			label := firstString(m, "label", "name", "title", "text")
			desc := firstString(m, "description", "detail")
			kind := firstString(m, "kind", "type")
			if id == "" && label != "" {
				id = label
			}
			if label == "" {
				label = id
			}
			add(HubQuestionOption{ID: id, Label: label, Description: desc, Kind: kind})
		}
	}
	for _, m := range gatherMaps(roots...) {
		for _, key := range []string{"options", "choices", "enum"} {
			switch list := m[key].(type) {
			case []any:
				parseList(list)
			}
		}
	}
	return out
}

func findRequestedSchema(roots ...map[string]any) map[string]any {
	for _, m := range gatherMaps(roots...) {
		if schema, ok := m["requestedSchema"].(map[string]any); ok {
			if props, ok := schema["properties"].(map[string]any); ok {
				for _, v := range props {
					if pm, ok := v.(map[string]any); ok {
						return pm
					}
				}
			}
			return schema
		}
	}
	return nil
}

// AnswerPayload builds the POST answer body from a flattened question and
// the chosen option id, free text or action. Empty fields are omitted.
func (q *HubQuestion) AnswerPayload(optionID, text, action string) map[string]any {
	body := map[string]any{}
	if q != nil && q.ID != "" {
		body["question_id"] = q.ID
	}
	if optionID != "" {
		body["option_id"] = optionID
		body["answer"] = optionID
	} else if text != "" {
		body["answer"] = text
	}
	if action == "" {
		action = "select"
	}
	if optionID != "" && q != nil {
		for _, opt := range q.Options {
			if opt.ID == optionID {
				kind := strings.ToLower(opt.Kind + " " + opt.ID + " " + opt.Label)
				switch {
				case strings.Contains(kind, "reject"), strings.Contains(kind, "deny"), strings.Contains(kind, "decline"):
					action = "decline"
				case strings.Contains(kind, "cancel"):
					action = "cancel"
				case strings.Contains(strings.ToLower(q.Method), "ask") && opt.Kind == "":
					action = "select"
				default:
					action = "accept"
				}
				break
			}
		}
	} else if q != nil && q.Method != "" && optionID == "" && text != "" && action == "select" {
		if strings.Contains(strings.ToLower(q.Method), "elicitation") {
			action = "accept"
		}
	}
	body["action"] = action
	return body
}
