// Package acp implements the Agent-Client Protocol server for Star.
//
// ACP allows external clients (web, desktop, mobile) to drive Star as an
// agent server over stdio using JSON-RPC.
package acp

import (
	"context"
	"log/slog"
	"os"
	"os/signal"
	"syscall"

	"github.com/coder/acp-go-sdk"
)

// Server manages the ACP connection lifecycle.
type Server struct {
	ctx    context.Context
	cancel context.CancelFunc
	agent  *Agent
}

// NewServer creates a new ACP server.
func NewServer(ctx context.Context) *Server {
	ctx, cancel := signal.NotifyContext(ctx, os.Interrupt, os.Kill, syscall.SIGTERM)
	return &Server{
		ctx:    ctx,
		cancel: cancel,
	}
}

// Run starts the ACP server and blocks until the connection closes.
func (s *Server) Run(agent *Agent) error {
	s.agent = agent
	slog.Info("Starting ACP server")
	// Record the sessions this desktop client shows before any request
	// arrives, so the terminal never repeats a notice Paseo sends.
	agent.enablePresence()

	// The pinned ACP library has no `session/fork` method, so the bridge
	// answers that one call and passes everything else through untouched.
	bridge := newForkBridge(agent, os.Stdout)
	conn := acp.NewAgentSideConnection(agent, bridge, bridge.reader())
	conn.SetLogger(slog.Default())
	agent.SetAgentConnection(conn)
	go bridge.Run(os.Stdin)

	select {
	case <-conn.Done():
		slog.Debug("ACP client disconnected")
	case <-s.ctx.Done():
		slog.Debug("ACP server received shutdown signal")
	}

	return nil
}

// Shutdown performs graceful shutdown, stopping all active sinks.
func (s *Server) Shutdown() {
	if s.agent != nil {
		s.agent.Shutdown()
	}
	s.cancel()
}
