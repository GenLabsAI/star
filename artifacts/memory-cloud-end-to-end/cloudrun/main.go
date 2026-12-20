// Command cloudrun drives one real Star cloud turn (internal/cloud
// RunCloudSession) against the local proof backend. It is the same entry
// the TUI calls from AgentRunCloud; only the message store is a small
// in-memory recorder instead of SQLite, so the proof can print exactly
// what the turn wrote.
package main

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"strings"
	"sync"
	"time"

	"github.com/charmbracelet/crush/internal/cloud"
	"github.com/charmbracelet/crush/internal/message"
)

type recorder struct {
	message.Service
	mu    sync.Mutex
	byID  map[string]message.Message
	order []string
	next  int
}

func newRecorder() *recorder { return &recorder{byID: map[string]message.Message{}} }

func (r *recorder) Create(_ context.Context, sessionID string, params message.CreateMessageParams) (message.Message, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.next++
	id := fmt.Sprintf("m%d", r.next)
	msg := message.Message{ID: id, SessionID: sessionID, Role: params.Role, Parts: params.Parts, Model: params.Model, Provider: params.Provider}
	r.byID[id] = msg
	r.order = append(r.order, id)
	return msg, nil
}

func (r *recorder) Update(_ context.Context, msg message.Message) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.byID[msg.ID] = msg
	return nil
}

func (r *recorder) Flush(_ context.Context, _ string) error { return nil }
func (r *recorder) FlushAll(_ context.Context) error        { return nil }
func (r *recorder) List(_ context.Context, _ string) ([]message.Message, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	out := make([]message.Message, 0, len(r.order))
	for _, id := range r.order {
		out = append(out, r.byID[id])
	}
	return out, nil
}

func (r *recorder) transcript() []map[string]any {
	r.mu.Lock()
	defer r.mu.Unlock()
	var out []map[string]any
	for _, id := range r.order {
		msg := r.byID[id]
		var text strings.Builder
		for _, part := range msg.Parts {
			if t, ok := part.(message.TextContent); ok {
				text.WriteString(t.Text)
			}
		}
		out = append(out, map[string]any{"role": string(msg.Role), "text": text.String(), "model": msg.Model})
	}
	return out
}

func main() {
	prompt := "Remember that this project builds with pnpm."
	if len(os.Args) > 1 {
		prompt = os.Args[1]
	}
	opts, err := cloud.RunOptionsFromEnv("local-stub-model", "local")
	if err != nil {
		fmt.Fprintln(os.Stderr, "options:", err)
		os.Exit(1)
	}
	opts.Repo = cloud.Repo{URL: "https://github.com/acme/widget", Host: "github.com", Owner: "acme", Name: "widget", Branch: "main"}
	opts.GitToken = ""
	opts.OnCloudSession = func(id string) { fmt.Println("cloud_session_id:", id) }

	client := cloud.NewClient(opts.BaseURL, opts.UserToken, "")
	ctx, cancel := context.WithTimeout(context.Background(), 90*time.Second)
	defer cancel()
	rec := newRecorder()
	start := time.Now()
	err = client.RunCloudSession(ctx, rec, nil, "star-local-session-1", prompt, nil, opts)
	result := map[string]any{
		"base_url": opts.BaseURL,
		"model":    opts.Model, "model_base_url": opts.ModelBaseURL,
		"repo":       opts.Repo.Summary(),
		"duration_s": time.Since(start).Seconds(),
		"transcript": rec.transcript(),
	}
	if err != nil {
		result["error"] = err.Error()
	}
	out, _ := json.MarshalIndent(result, "", "  ")
	fmt.Println(string(out))
	if err != nil {
		os.Exit(1)
	}
}
