// Package harness runs the Claude Code harness as star's model-call loop
// over the Agent Client Protocol.
//
// The harness is a separate process. @agentclientprotocol/claude-agent-acp
// wraps Claude Code and speaks ACP over stdio, so Claude Code keeps its
// own tools, subagents, hooks, memory files and permission decisions while
// star keeps its own terminal UI. This package is the ACP client side: it
// starts the process, sends one prompt, turns the harness's session
// updates into the same message-store writes the local coordinator makes,
// and answers the harness's requests (file access and permission
// prompts) from star.
package harness

import (
	"bufio"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"log/slog"
	"os/exec"
	"strings"
	"sync"
	"time"
)

// Client is one running ACP agent process spoken to over stdio.
type Client struct {
	cmd    *exec.Cmd
	stdin  io.WriteCloser
	stdout io.ReadCloser
	stderr *tailBuffer

	writeMu sync.Mutex
	mu      sync.Mutex
	nextID  int64
	pending map[int64]chan rpcResult

	onUpdate  func(json.RawMessage)
	onRequest func(method string, params json.RawMessage) (any, error)

	done    chan struct{}
	readErr error
}

type rpcResult struct {
	result json.RawMessage
	err    error
}

type rpcError struct {
	Code    int    `json:"code"`
	Message string `json:"message"`
	Data    any    `json:"data,omitempty"`
}

func (e *rpcError) Error() string {
	if e.Message == "" {
		return fmt.Sprintf("json-rpc error %d", e.Code)
	}
	return e.Message
}

type rpcFrame struct {
	JSONRPC string          `json:"jsonrpc"`
	ID      json.RawMessage `json:"id,omitempty"`
	Method  string          `json:"method,omitempty"`
	Params  json.RawMessage `json:"params,omitempty"`
	Result  json.RawMessage `json:"result,omitempty"`
	Error   *rpcError       `json:"error,omitempty"`
}

// Start launches the agent process and begins reading its frames.
// onUpdate receives the params of every session/update notification;
// onRequest answers agent-to-client requests.
func Start(command []string, dir string, env []string, onUpdate func(json.RawMessage), onRequest func(string, json.RawMessage) (any, error)) (*Client, error) {
	if len(command) == 0 {
		return nil, fmt.Errorf("no harness command configured")
	}
	cmd := exec.Command(command[0], command[1:]...)
	cmd.Dir = dir
	cmd.Env = env
	stdin, err := cmd.StdinPipe()
	if err != nil {
		return nil, fmt.Errorf("Failed to open harness stdin: %w", err)
	}
	stdout, err := cmd.StdoutPipe()
	if err != nil {
		return nil, fmt.Errorf("Failed to open harness stdout: %w", err)
	}
	stderrPipe, err := cmd.StderrPipe()
	if err != nil {
		return nil, fmt.Errorf("Failed to open harness stderr: %w", err)
	}
	c := &Client{
		cmd:       cmd,
		stdin:     stdin,
		stdout:    stdout,
		stderr:    &tailBuffer{limit: 8 << 10},
		pending:   make(map[int64]chan rpcResult),
		onUpdate:  onUpdate,
		onRequest: onRequest,
		done:      make(chan struct{}),
	}
	if err := cmd.Start(); err != nil {
		return nil, fmt.Errorf("Failed to start the Claude Code harness (%s): %w", command[0], err)
	}
	go c.drainStderr(stderrPipe)
	go c.readLoop()
	return c, nil
}

// drainStderr keeps the last few kilobytes of the harness log so a failed
// start can say what went wrong instead of only "process exited".
func (c *Client) drainStderr(r io.Reader) {
	buf := make([]byte, 4096)
	for {
		n, err := r.Read(buf)
		if n > 0 {
			c.stderr.Write(buf[:n])
		}
		if err != nil {
			return
		}
	}
}

// Log returns the harness's recent stderr output.
func (c *Client) Log() string {
	if c.stderr == nil {
		return ""
	}
	return c.stderr.String()
}

func (c *Client) readLoop() {
	reader := bufio.NewReaderSize(c.stdout, 64<<10)
	for {
		line, err := reader.ReadBytes('\n')
		if trimmed := strings.TrimSpace(string(line)); trimmed != "" {
			c.handleLine([]byte(trimmed))
		}
		if err != nil {
			c.fail(err)
			return
		}
	}
}

func (c *Client) handleLine(line []byte) {
	var frame rpcFrame
	if err := json.Unmarshal(line, &frame); err != nil {
		slog.Debug("Unparsed harness frame", "error", err)
		return
	}

	switch {
	case frame.Method != "" && len(frame.ID) > 0:
		// A request from the agent: answer it off the read loop.
		id := append(json.RawMessage(nil), frame.ID...)
		params := append(json.RawMessage(nil), frame.Params...)
		go func() {
			result, rerr := c.answer(frame.Method, params)
			response := map[string]any{"jsonrpc": "2.0", "id": json.RawMessage(id)}
			if rerr != nil {
				response["error"] = map[string]any{"code": -32000, "message": rerr.Error()}
			} else {
				response["result"] = result
			}
			if err := c.write(response); err != nil {
				slog.Debug("Failed to answer harness request", "method", frame.Method, "error", err)
			}
		}()
	case frame.Method != "":
		if frame.Method == "session/update" && c.onUpdate != nil {
			c.onUpdate(frame.Params)
		}
	default:
		id, ok := idOf(frame.ID)
		if !ok {
			return
		}
		c.mu.Lock()
		ch, found := c.pending[id]
		delete(c.pending, id)
		c.mu.Unlock()
		if !found {
			return
		}
		res := rpcResult{result: frame.Result}
		if frame.Error != nil {
			res.err = frame.Error
		}
		ch <- res
	}
}

func (c *Client) answer(method string, params json.RawMessage) (any, error) {
	if c.onRequest == nil {
		return nil, fmt.Errorf("method not supported: %s", method)
	}
	return c.onRequest(method, params)
}

func (c *Client) fail(err error) {
	c.mu.Lock()
	if c.readErr == nil {
		c.readErr = err
	}
	pending := c.pending
	c.pending = make(map[int64]chan rpcResult)
	c.mu.Unlock()
	for _, ch := range pending {
		ch <- rpcResult{err: fmt.Errorf("the Claude Code harness stopped: %w", err)}
	}
	select {
	case <-c.done:
	default:
		close(c.done)
	}
}

// Done reports the channel closed when the process stops answering.
func (c *Client) Done() <-chan struct{} { return c.done }

// Call sends a request and waits for its answer.
func (c *Client) Call(ctx context.Context, method string, params any, out any) error {
	c.mu.Lock()
	c.nextID++
	id := c.nextID
	ch := make(chan rpcResult, 1)
	c.pending[id] = ch
	c.mu.Unlock()

	request := map[string]any{"jsonrpc": "2.0", "id": id, "method": method}
	if params != nil {
		request["params"] = params
	}
	if err := c.write(request); err != nil {
		c.mu.Lock()
		delete(c.pending, id)
		c.mu.Unlock()
		return fmt.Errorf("Failed to send %s to the Claude Code harness: %w", method, err)
	}

	select {
	case res := <-ch:
		if res.err != nil {
			return res.err
		}
		if out != nil && len(res.result) > 0 {
			if err := json.Unmarshal(res.result, out); err != nil {
				return fmt.Errorf("Failed to decode %s result: %w", method, err)
			}
		}
		return nil
	case <-ctx.Done():
		c.mu.Lock()
		delete(c.pending, id)
		c.mu.Unlock()
		return ctx.Err()
	case <-c.done:
		c.mu.Lock()
		err := c.readErr
		c.mu.Unlock()
		if err == nil {
			err = errProcessExited
		}
		return fmt.Errorf("The Claude Code harness exited before answering %s: %w", method, err)
	}
}

// Notify sends a notification with no answer.
func (c *Client) Notify(method string, params any) error {
	notification := map[string]any{"jsonrpc": "2.0", "method": method}
	if params != nil {
		notification["params"] = params
	}
	return c.write(notification)
}

func (c *Client) write(v any) error {
	data, err := json.Marshal(v)
	if err != nil {
		return err
	}
	data = append(data, '\n')
	c.writeMu.Lock()
	defer c.writeMu.Unlock()
	_, err = c.stdin.Write(data)
	return err
}

// Close stops the harness process. It ends the stream first so a harness
// that flushes on EOF can exit on its own, then kills it after a grace.
func (c *Client) Close() {
	_ = c.stdin.Close()
	select {
	case <-c.done:
	case <-time.After(2 * time.Second):
	}
	if c.cmd.Process != nil {
		_ = c.cmd.Process.Kill()
	}
	_ = c.cmd.Wait()
}

// errProcessExited means the harness closed before it answered a call.
var errProcessExited = fmt.Errorf("process exited")

// idOf reads a JSON-RPC id that may be a number or a string.
func idOf(raw json.RawMessage) (int64, bool) {
	if len(raw) == 0 {
		return 0, false
	}
	var n int64
	if err := json.Unmarshal(raw, &n); err == nil {
		return n, true
	}
	return 0, false
}

// tailBuffer keeps the last limit bytes written to it.
type tailBuffer struct {
	mu    sync.Mutex
	limit int
	buf   []byte
}

func (t *tailBuffer) Write(p []byte) (int, error) {
	t.mu.Lock()
	defer t.mu.Unlock()
	t.buf = append(t.buf, p...)
	if len(t.buf) > t.limit {
		t.buf = t.buf[len(t.buf)-t.limit:]
	}
	return len(p), nil
}

func (t *tailBuffer) String() string {
	t.mu.Lock()
	defer t.mu.Unlock()
	return strings.TrimSpace(string(t.buf))
}
