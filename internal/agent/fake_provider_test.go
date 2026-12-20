package agent

import (
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"strings"
	"sync"
	"testing"
)

// scriptedCall is one tool call the fake model asks the agent to run.
type scriptedCall struct {
	ID        string
	Name      string
	Arguments string
}

// scriptedReply is one streaming model response. A reply with tool calls
// finishes with finish_reason "tool_calls"; otherwise it returns text and
// finishes with finish_reason "stop".
type scriptedReply struct {
	Text      string
	ToolCalls []scriptedCall
}

// rootPlaceholder is replaced with the test's working directory in tool call
// arguments, so scripts do not depend on t.TempDir's path.
const rootPlaceholder = "{{root}}"

func scriptedToolCall(id, name string, args map[string]any) scriptedCall {
	raw, err := json.Marshal(args)
	if err != nil {
		panic(err)
	}
	return scriptedCall{ID: id, Name: name, Arguments: string(raw)}
}

func scriptedText(text string) scriptedReply {
	return scriptedReply{Text: text}
}

func scriptedTools(calls ...scriptedCall) scriptedReply {
	return scriptedReply{ToolCalls: calls}
}

// scriptedTransport is an in-memory stand-in for the provider HTTP API. It
// serves the exact SSE response shape the OpenAI-compatible client parses, so
// the coder agent tests exercise request sending, tool call parsing and tool
// execution without a live provider or any network access.
type scriptedTransport struct {
	t        *testing.T
	root     string
	replies  []scriptedReply
	mu       sync.Mutex
	next     int
	requests int
}

func newScriptedTransport(t *testing.T, root string, replies ...scriptedReply) *scriptedTransport {
	t.Helper()
	tr := &scriptedTransport{t: t, root: root, replies: replies}
	t.Cleanup(func() {
		tr.mu.Lock()
		defer tr.mu.Unlock()
		if tr.requests == 0 {
			t.Errorf("agent sent no model request")
		}
	})
	return tr
}

func (tr *scriptedTransport) RoundTrip(req *http.Request) (*http.Response, error) {
	// The fetch and sourcegraph tools share this client. Answer them locally
	// so the tests never reach the network.
	switch req.URL.Host {
	case "sourcegraph.com":
		return jsonResponse(req, http.StatusOK, `{"data":{"search":{"results":{"matchCount":0,"limitHit":false,"resultCount":0,"approximateResultCount":"0","missing":[],"timedout":[],"indexUnavailable":false,"results":[]}}}}`), nil
	case "example-files.online-convert.com":
		return htmlResponse(req, http.StatusOK, "<html><body><h1>Example</h1><p>John Doe</p></body></html>"), nil
	}
	if req.URL.Host != "hyper.charm.land" || req.URL.Path != "/v1/chat/completions" {
		return nil, fmt.Errorf("unexpected request URL: %s", req.URL)
	}

	body, err := io.ReadAll(req.Body)
	if err != nil {
		return nil, err
	}
	if err := req.Body.Close(); err != nil {
		return nil, err
	}
	var payload struct {
		Model string            `json:"model"`
		Tools []json.RawMessage `json:"tools"`
	}
	if err := json.Unmarshal(body, &payload); err != nil {
		return nil, fmt.Errorf("decode model request: %w", err)
	}
	if payload.Model == "" {
		payload.Model = "prism-flash"
	}

	// Side traffic such as title generation sends no tools. Answer it without
	// consuming a scripted agent step.
	if len(payload.Tools) == 0 {
		return sseResponse(req, payload.Model, scriptedText("Test Title")), nil
	}

	tr.mu.Lock()
	replyIndex := tr.next
	tr.next++
	tr.requests++
	tr.mu.Unlock()
	if replyIndex >= len(tr.replies) {
		return nil, fmt.Errorf("unexpected model request %d (script has %d replies)", replyIndex+1, len(tr.replies))
	}
	reply := tr.replies[replyIndex]
	reply.ToolCalls = append([]scriptedCall(nil), reply.ToolCalls...)
	for i := range reply.ToolCalls {
		reply.ToolCalls[i].Arguments = tr.withRoot(reply.ToolCalls[i].Arguments)
	}
	return sseResponse(req, payload.Model, reply), nil
}

func (tr *scriptedTransport) withRoot(args string) string {
	return strings.ReplaceAll(args, rootPlaceholder, tr.root)
}

func sseResponse(req *http.Request, model string, reply scriptedReply) *http.Response {
	const id = "chatcmpl-test"
	var b strings.Builder
	writeChunk := func(choices any) {
		chunk := map[string]any{
			"id":      id,
			"object":  "chat.completion.chunk",
			"created": 1,
			"model":   model,
			"choices": choices,
		}
		raw, err := json.Marshal(chunk)
		if err != nil {
			panic(err)
		}
		fmt.Fprintf(&b, "data: %s\n\n", raw)
	}

	if len(reply.ToolCalls) > 0 {
		calls := make([]map[string]any, 0, len(reply.ToolCalls))
		for i, tc := range reply.ToolCalls {
			calls = append(calls, map[string]any{
				"index": i,
				"id":    tc.ID,
				"type":  "function",
				"function": map[string]any{
					"name":      tc.Name,
					"arguments": tc.Arguments,
				},
			})
		}
		writeChunk([]map[string]any{{
			"index": 0,
			"delta": map[string]any{
				"role":       "assistant",
				"content":    nil,
				"tool_calls": calls,
			},
			"finish_reason": nil,
		}})
		writeChunk([]map[string]any{{
			"index":         0,
			"delta":         map[string]any{},
			"finish_reason": "tool_calls",
		}})
	} else {
		writeChunk([]map[string]any{{
			"index": 0,
			"delta": map[string]any{
				"role":    "assistant",
				"content": reply.Text,
			},
			"finish_reason": nil,
		}})
		writeChunk([]map[string]any{{
			"index":         0,
			"delta":         map[string]any{},
			"finish_reason": "stop",
		}})
	}
	b.WriteString("data: [DONE]\n\n")

	header := http.Header{}
	header.Set("Content-Type", "text/event-stream")
	return &http.Response{
		StatusCode: http.StatusOK,
		Status:     "200 OK",
		Header:     header,
		Body:       io.NopCloser(strings.NewReader(b.String())),
		Request:    req,
		ProtoMajor: 1,
		ProtoMinor: 1,
	}
}

func jsonResponse(req *http.Request, status int, body string) *http.Response {
	header := http.Header{}
	header.Set("Content-Type", "application/json")
	return &http.Response{
		StatusCode: status,
		Status:     fmt.Sprintf("%d %s", status, http.StatusText(status)),
		Header:     header,
		Body:       io.NopCloser(strings.NewReader(body)),
		Request:    req,
		ProtoMajor: 1,
		ProtoMinor: 1,
	}
}

func htmlResponse(req *http.Request, status int, body string) *http.Response {
	header := http.Header{}
	header.Set("Content-Type", "text/html; charset=utf-8")
	return &http.Response{
		StatusCode: status,
		Status:     fmt.Sprintf("%d %s", status, http.StatusText(status)),
		Header:     header,
		Body:       io.NopCloser(strings.NewReader(body)),
		Request:    req,
		ProtoMajor: 1,
		ProtoMinor: 1,
	}
}
