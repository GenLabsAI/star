package cloud

// Settling a cloud session without a model step.
//
// The return snapshot runs from the resume hook, which the runner executes
// before a model step. The only trigger Star had was to start a turn, so a
// handback paid for one model call whose only purpose was to wake the hook.
// This file adds the cheaper trigger Star can reach on its own: attach to
// the session, hand the runner its resume script, and detach without ever
// sending session/prompt. No prompt means no inference; the platform pays a
// runner wake and one shell script, not tokens.
//
// Whether the runner runs the resume hook on a promptless attach is the
// platform's business, so the caller does not assume it: it asks the
// repository afterwards whether a new snapshot appeared, and falls back to
// the wake turn when it did not.

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"sync/atomic"
	"time"

	"github.com/coder/acp-go-sdk"
	"github.com/coder/websocket"
)

// settleGrace bounds how long the attach waits for the runner's resume hook
// before detaching. The hook is a git pack and one push; a runner that has
// not finished by then is either cold or not running hooks without a
// prompt, and the caller falls back to the wake turn either way.
const settleGrace = 20 * time.Second

// settleUnsupported is set once a runner has attached and produced nothing.
// Measured on the real platform: the resume hook belongs to the model step,
// so a promptless attach never runs it. A process pays for at most one
// probe and then goes straight to the wake turn, and a restarted Star
// re-probes in case the platform grew the hook.
var settleUnsupported atomic.Bool

// ErrSettleNoHook means the runner attached and answered but produced no
// evidence of running the resume hook. The caller should wake the session
// instead of waiting.
var ErrSettleNoHook = errors.New("cloud runner did not run the resume hook without a prompt")

// SettleCloudSession attaches to the session's cloud runner with its resume
// script and detaches without a prompt. It returns nil only when the runner
// reported work from the hook; ErrSettleNoHook means the caller must fall
// back to a turn.
func (c *Client) SettleCloudSession(ctx context.Context, opts RunOptions, starSessionID string) error {
	if c == nil || c.httpClient == nil {
		return fmt.Errorf("Cloud mode needs a client")
	}
	if opts.ResumeScript == "" {
		return fmt.Errorf("Cloud settle needs the resume script that snapshots the tree")
	}
	if settleUnsupported.Load() {
		return ErrSettleNoHook
	}
	cloudSessionID, relayURL, _, err := c.CreateACPSession(ctx, starSessionID)
	if err != nil {
		return err
	}
	// A settle must attach to the machine the caller named, not to whatever
	// the platform substituted for it. A fresh workspace answers the attach
	// and produces no snapshot, which is worse than a clear failure.
	if err := expectCloudSession(opts, cloudSessionID); err != nil {
		return err
	}
	slog.Info("Cloud settle attach", "cloudSession", cloudSessionID)

	dialCtx, cancelDial := context.WithTimeout(ctx, initTimeout)
	conn, resp, err := websocket.Dial(dialCtx, relayURL, nil)
	cancelDial()
	if err != nil {
		closeDialResponse(resp)
		return fmt.Errorf("Failed to attach to the cloud runner: %w", err)
	}
	stream := newRelayStream(ctx, conn)
	defer stream.close()

	// Wait for readiness like the turn path does; older runners never send
	// the frame, so a timeout here is not fatal.
	if msg, rerr := stream.next(3 * time.Second); rerr == nil {
		if msg.Method == "exit" || msg.Type == "exit" {
			return fmt.Errorf("Cloud runner exited before the settle attach")
		}
	}

	if err := stream.write(map[string]any{
		"type":        "acp_init",
		"model":       opts.Model,
		"base_url":    opts.ModelBaseURL,
		"api_key":     opts.ModelAPIKey,
		"git_token":   opts.GitToken,
		"repo_url":    opts.Repo.URL,
		"repo_branch": opts.Repo.Branch,
		"repo_commit": opts.Repo.Commit,
		"resume_key":  starSessionID,
		// No setup script: a settle must never rebuild or re-apply the
		// tree, only snapshot what is already there.
		"setup_script":  "",
		"setup_hash":    "",
		"resume_script": opts.ResumeScript,
	}); err != nil {
		return fmt.Errorf("Failed to configure the cloud runner: %w", err)
	}
	if err := stream.write(rpcMsg{
		JSONRPC: "2.0", ID: 1, Method: "initialize",
		Params: map[string]any{"protocolVersion": 1},
	}); err != nil {
		return fmt.Errorf("Failed to initialize the cloud runner: %w", err)
	}
	if _, err := waitFor(ctx, stream, 1, initTimeout); err != nil {
		return fmt.Errorf("Cloud ACP initialize failed: %w", err)
	}
	if err := stream.write(rpcMsg{
		JSONRPC: "2.0", ID: 2, Method: "session/new",
		Params: map[string]any{"cwd": "/tmp", "mcpServers": anyList(nil)},
	}); err != nil {
		return fmt.Errorf("Failed to open a cloud session: %w", err)
	}
	if _, err := waitFor(ctx, stream, 2, settleGrace); err != nil {
		return fmt.Errorf("Cloud ACP session/new failed: %w", err)
	}

	// Deliberately no session/prompt. Listen for the hook's own output; the
	// harness echoes the resume script's stdout as a session/update text
	// frame, and the handoff snapshot block prints one line when it pushes.
	deadline := time.Now().Add(settleGrace)
	for {
		left := time.Until(deadline)
		if left <= 0 {
			settleUnsupported.Store(true)
			return ErrSettleNoHook
		}
		msg, rerr := stream.next(left)
		if rerr != nil {
			settleUnsupported.Store(true)
			return ErrSettleNoHook
		}
		if msg.Method == "exit" || msg.Type == "exit" {
			settleUnsupported.Store(true)
			return ErrSettleNoHook
		}
		if msg.Method == "session/update" && frameText(msg) != "" {
			slog.Info("Cloud settle saw hook output", "text", frameText(msg))
			return nil
		}
	}
}

// frameText returns the agent text of a session/update frame. The resume
// hook's stdout reaches the viewer through the same channel as the agent's
// prose, which is the only evidence a promptless attach gets that the hook
// ran at all.
func frameText(msg rpcMsg) string {
	if msg.Method != "session/update" || msg.Params == nil {
		return ""
	}
	data, err := json.Marshal(msg.Params)
	if err != nil {
		return ""
	}
	var notification acp.SessionNotification
	if err := json.Unmarshal(data, &notification); err != nil {
		return ""
	}
	if notification.Update.AgentMessageChunk == nil {
		return ""
	}
	return contentBlockText(notification.Update.AgentMessageChunk.Content)
}

// waitFor reads until the response with the given JSON-RPC id arrives.
func waitFor(ctx context.Context, stream *relayStream, id int, timeout time.Duration) (rpcMsg, error) {
	for {
		msg, err := stream.next(timeout)
		if err != nil {
			return rpcMsg{}, err
		}
		if msg.Method == "exit" || msg.Type == "exit" {
			return rpcMsg{}, fmt.Errorf("Cloud runner exited before responding")
		}
		if msg.Method == "" && fmt.Sprint(msg.ID) == fmt.Sprint(id) {
			return msg, nil
		}
		if ctx.Err() != nil {
			return rpcMsg{}, ctx.Err()
		}
	}
}
