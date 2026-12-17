// Recording proxy for the issue #41 proof.
//
// Star talks to this local proxy as if it were the live GenLabs API. The
// proxy forwards session creation to https://api.genlabs.dev and rewrites
// the returned relay URL to itself, then pumps the live cloud relay
// websocket while saving the session/prompt frame Star sends to the cloud
// runner. The cloud itself is real; only the frames are recorded on the way.
package main

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"log"
	"net/http"
	"net/url"
	"os"
	"strings"
	"sync"
	"time"

	"github.com/coder/websocket"
)

const upstreamBase = "https://api.genlabs.dev"

var (
	port       string
	logFile    *os.File
	promptFile string
	logMu      sync.Mutex
)

func main() {
	port = os.Args[1]
	logPath := os.Args[2]
	promptFile = os.Args[3]
	var err error
	logFile, err = os.Create(logPath)
	if err != nil {
		log.Fatal(err)
	}
	defer logFile.Close()
	mux := http.NewServeMux()
	mux.HandleFunc("/deca/v1/cloud/acp/session", handleCreate)
	mux.HandleFunc("/relay", handleRelay)
	log.Printf("recording proxy on 127.0.0.1:%s", port)
	if err := http.ListenAndServe("127.0.0.1:"+port, mux); err != nil {
		log.Fatal(err)
	}
}

func record(v map[string]any) {
	data, _ := json.Marshal(v)
	logMu.Lock()
	_, _ = logFile.Write(append(data, '\n'))
	_ = logFile.Sync()
	logMu.Unlock()
}

func handleCreate(w http.ResponseWriter, r *http.Request) {
	body, _ := io.ReadAll(r.Body)
	req, err := http.NewRequestWithContext(r.Context(), r.Method, upstreamBase+r.URL.RequestURI(), bytes.NewReader(body))
	if err != nil {
		http.Error(w, err.Error(), http.StatusBadGateway)
		return
	}
	for _, name := range []string{"Authorization", "Cookie", "Content-Type", "User-Agent"} {
		if v := r.Header.Get(name); v != "" {
			req.Header.Set(name, v)
		}
	}
	resp, err := (&http.Client{Timeout: 120 * time.Second}).Do(req)
	if err != nil {
		http.Error(w, err.Error(), http.StatusBadGateway)
		return
	}
	defer resp.Body.Close()
	respBody, _ := io.ReadAll(resp.Body)
	record(map[string]any{"event": "session_create_forwarded", "status": resp.StatusCode})
	var out map[string]any
	if json.Unmarshal(respBody, &out) == nil {
		if raw, ok := out["relay_url"].(string); ok && raw != "" {
			out["relay_url"] = "ws://127.0.0.1:" + port + "/relay?upstream=" + url.QueryEscape(raw)
			record(map[string]any{"event": "relay_url_rewritten", "session_id": out["session_id"], "upstream": raw})
			if encoded, err := json.Marshal(out); err == nil {
				respBody = encoded
			}
		}
	}
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(resp.StatusCode)
	_, _ = w.Write(respBody)
}

func handleRelay(w http.ResponseWriter, r *http.Request) {
	target := r.URL.Query().Get("upstream")
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	upstream, _, err := websocket.Dial(ctx, target, nil)
	if err != nil {
		log.Printf("upstream dial: %v", err)
		http.Error(w, "upstream dial failed", http.StatusBadGateway)
		return
	}
	defer upstream.Close(websocket.StatusNormalClosure, "done")
	client, err := websocket.Accept(w, r, nil)
	if err != nil {
		return
	}
	defer client.Close(websocket.StatusNormalClosure, "done")
	upstream.SetReadLimit(16 << 20)
	client.SetReadLimit(16 << 20)
	record(map[string]any{"event": "relay_connected"})

	var wg sync.WaitGroup
	wg.Add(2)
	go func() {
		defer wg.Done()
		defer cancel()
		for {
			typ, data, err := client.Read(ctx)
			if err != nil {
				return
			}
			inspectFrame(data)
			if err := upstream.Write(ctx, typ, data); err != nil {
				return
			}
		}
	}()
	go func() {
		defer wg.Done()
		defer cancel()
		for {
			typ, data, err := upstream.Read(ctx)
			if err != nil {
				return
			}
			if err := client.Write(ctx, typ, data); err != nil {
				return
			}
		}
	}()
	wg.Wait()
}

func inspectFrame(data []byte) {
	if len(data) == 0 {
		return
	}
	raw := data
	if raw[0] <= 0x03 {
		raw = raw[1:]
	}
	var frame map[string]any
	if json.Unmarshal(raw, &frame) != nil {
		return
	}
	if frame["type"] == "acp_init" {
		record(map[string]any{
			"event":    "acp_init",
			"model":    frame["model"],
			"base_url": frame["base_url"],
			"repo_url": frame["repo_url"],
		})
	}
	if frame["method"] == "session/prompt" {
		params, _ := frame["params"].(map[string]any)
		blocks, _ := params["prompt"].([]any)
		var text strings.Builder
		for _, rawBlock := range blocks {
			block, _ := rawBlock.(map[string]any)
			if t, ok := block["text"].(string); ok {
				text.WriteString(t)
			}
		}
		full := text.String()
		_ = os.WriteFile(promptFile, []byte(full), 0o600)
		record(map[string]any{
			"event":        "session_prompt",
			"prompt_bytes": len(full),
			"has_first":    strings.Contains(full, "first local"),
			"user_turns":   strings.Count(full, ": user ==="),
		})
		fmt.Fprintf(os.Stderr, "recorded cloud prompt (%d bytes)\n", len(full))
	}
}
