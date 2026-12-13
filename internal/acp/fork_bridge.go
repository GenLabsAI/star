package acp

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"io"
	"log/slog"
	"path/filepath"
	"sync"

	"github.com/charmbracelet/crush/internal/fork"
)

// The ACP library pinned by go.mod (acp-go-sdk v0.6.3) has no method for
// the unstable `session/fork` call: its Agent-side dispatch answers it with
// "method not found", and its capabilities type has no field to advertise
// it. Bumping the library is not a small change: the next versions that
// have fork also replace session model selection with config options, so
// the whole ACP agent would have to move with them.
//
// The forkBridge answers `session/fork` itself, advertises
// `sessionCapabilities.fork` on the initialize response, and forwards every
// other message to the library unchanged. It is the only Star-specific
// protocol code in this file; when the library gains the method, this file
// can go.

// forkSessioner forks a session and returns the id of the copy.
type forkSessioner interface {
	ForkSession(ctx context.Context, sourceSessionID string) (string, error)
}

// forkBridge sits between the ACP library and the client's stdio.
type forkBridge struct {
	forker forkSessioner
	out    io.Writer      // the real stdout, shared with the library
	pipeR  *io.PipeReader // read by the library
	pipeW  *io.PipeWriter // written by the bridge

	writeMu sync.Mutex
}

// newForkBridge builds a bridge that writes to stdout. The library must
// write to the returned bridge and read from reader().
func newForkBridge(forker forkSessioner, stdout io.Writer) *forkBridge {
	r, w := io.Pipe()
	return &forkBridge{
		forker: forker,
		out:    stdout,
		pipeR:  r,
		pipeW:  w,
	}
}

// reader is the input the ACP library should read.
func (b *forkBridge) reader() io.Reader { return b.pipeR }

// Write is the output the ACP library should write to. It adds the fork
// capability to the initialize response and passes everything else through.
func (b *forkBridge) Write(p []byte) (int, error) {
	line := b.addForkCapability(p)
	if err := b.writeLine(line); err != nil {
		return 0, err
	}
	return len(p), nil
}

// Run pumps the client's stdin into the library. It blocks until stdin
// closes, then closes the library's input.
func (b *forkBridge) Run(stdin io.Reader) {
	defer b.pipeW.Close() //nolint:errcheck

	scanner := bufio.NewScanner(stdin)
	scanner.Buffer(make([]byte, 0, 1<<20), maxACPLineSize)
	for scanner.Scan() {
		line := append([]byte(nil), scanner.Bytes()...)
		if b.handleFork(line) {
			continue
		}
		if _, err := b.pipeW.Write(append(line, '\n')); err != nil {
			return
		}
	}
	if err := scanner.Err(); err != nil && !errors.Is(err, io.EOF) {
		slog.Error("Failed to read an ACP message", "error", err)
	}
}

// maxACPLineSize matches the library's own limit.
const maxACPLineSize = 10 << 20

// handleFork answers a `session/fork` request and reports whether the line
// was consumed.
func (b *forkBridge) handleFork(line []byte) bool {
	var req struct {
		ID     json.RawMessage `json:"id"`
		Method string          `json:"method"`
		Params json.RawMessage `json:"params"`
	}
	if err := json.Unmarshal(line, &req); err != nil || req.Method != "session/fork" {
		return false
	}
	if len(req.ID) == 0 || string(req.ID) == "null" {
		// A notification has no answer. There is nothing to do with it.
		return true
	}
	go b.answerFork(req.ID, req.Params)
	return true
}

func (b *forkBridge) answerFork(id json.RawMessage, params json.RawMessage) {
	var p struct {
		SessionID string `json:"sessionId"`
		Cwd       string `json:"cwd"`
	}
	if err := json.Unmarshal(params, &p); err != nil || p.SessionID == "" {
		b.writeError(id, -32602, "sessionId is required")
		return
	}
	if p.Cwd != "" && !filepath.IsAbs(p.Cwd) {
		b.writeError(id, -32602, "cwd must be an absolute path")
		return
	}

	forked, err := b.forker.ForkSession(context.Background(), p.SessionID)
	if err != nil {
		// A refusal is the user's answer and reads as the sentence the
		// terminal and `star run --fork` use. Anything else is ours to
		// report as a failure.
		if refusal, ok := fork.AsRefusal(err); ok {
			b.writeError(id, -32602, refusal.Error())
			return
		}
		slog.Error("Failed to fork an ACP session", "session_id", p.SessionID, "error", err)
		b.writeError(id, -32603, fork.Message(err))
		return
	}

	slog.Info("ACP session forked", "source", p.SessionID, "fork", forked)
	payload, err := json.Marshal(map[string]any{
		"jsonrpc": "2.0",
		"id":      id,
		"result":  map[string]any{"sessionId": forked},
	})
	if err != nil {
		b.writeError(id, -32603, "failed to encode the fork response")
		return
	}
	if err := b.writeLine(payload); err != nil {
		slog.Error("Failed to write an ACP fork response", "error", err)
	}
}

func (b *forkBridge) writeError(id json.RawMessage, code int, message string) {
	payload, err := json.Marshal(map[string]any{
		"jsonrpc": "2.0",
		"id":      id,
		"error":   map[string]any{"code": code, "message": message},
	})
	if err != nil {
		return
	}
	if err := b.writeLine(payload); err != nil {
		slog.Error("Failed to write an ACP error", "error", err)
	}
}

// writeLine writes one JSON-RPC message, framed with a newline. The library
// writes on its own goroutines, so every write goes through one lock.
func (b *forkBridge) writeLine(line []byte) error {
	b.writeMu.Lock()
	defer b.writeMu.Unlock()
	if _, err := b.out.Write(line); err != nil {
		return err
	}
	_, err := b.out.Write([]byte("\n"))
	return err
}

// addForkCapability adds `sessionCapabilities: {fork: {}}` to an initialize
// response so a client that gates on the capability offers the exact fork.
// Any other message is returned unchanged.
func (b *forkBridge) addForkCapability(line []byte) []byte {
	var msg map[string]json.RawMessage
	if err := json.Unmarshal(line, &msg); err != nil {
		return line
	}
	result, ok := msg["result"]
	if !ok {
		return line
	}
	var res map[string]json.RawMessage
	if err := json.Unmarshal(result, &res); err != nil {
		return line
	}
	capsRaw, ok := res["agentCapabilities"]
	if !ok {
		return line
	}
	var caps map[string]json.RawMessage
	if err := json.Unmarshal(capsRaw, &caps); err != nil {
		return line
	}
	if _, done := caps["sessionCapabilities"]; done {
		return line
	}
	caps["sessionCapabilities"] = json.RawMessage(`{"fork":{}}`)
	encodedCaps, err := json.Marshal(caps)
	if err != nil {
		return line
	}
	res["agentCapabilities"] = encodedCaps
	encodedRes, err := json.Marshal(res)
	if err != nil {
		return line
	}
	msg["result"] = encodedRes
	encoded, err := json.Marshal(msg)
	if err != nil {
		return line
	}
	return encoded
}
