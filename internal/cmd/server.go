package cmd

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"os"
	"os/signal"
	"strings"
	"syscall"
	"time"

	"github.com/charmbracelet/crush/internal/config"
	crushlog "github.com/charmbracelet/crush/internal/log"
	"github.com/charmbracelet/crush/internal/pairing"
	"github.com/charmbracelet/crush/internal/server"
	"github.com/charmbracelet/x/term"
	"github.com/spf13/cobra"
)

var (
	serverHost           string
	serverAllowRemote    bool
	serverPairToken      string
	serverPairFile       string
	serverPairWorkspaces []string
	serverApprovalFile   string
)

func init() {
	serverCmd.Flags().StringVarP(&serverHost, "host", "H", server.DefaultHost(), "Server host  (HTTP, TCP or Unix socket)")
	serverCmd.Flags().StringVar(&serverPairToken, "pair-token", "", "Require this pairing token on every request (see `star pair`)")
	serverCmd.Flags().StringVar(&serverPairFile, "pair-file", "", "Read the pairing token from this file")
	serverCmd.Flags().StringArrayVar(&serverPairWorkspaces, "pair-workspace", nil, "Limit the paired peer to this workspace directory (repeatable)")
	serverCmd.Flags().StringVar(&serverApprovalFile, "pair-approval-file", "", "Require a current approval code from this file before running commands (see `star pair --approval`)")
	serverCmd.Flags().BoolVar(&serverAllowRemote, "allow-remote", false, "Allow a TCP host other machines can reach (the API is unauthenticated)")
	rootCmd.AddCommand(serverCmd)
}

var serverCmd = &cobra.Command{
	Use:   "server",
	Short: "Start the Star server",
	Long: `Start the Crush server.

Usage:

  # Serve over HTTP
  crush server --host http://127.0.0.1:8080

  # Serve over TCP
  crush server --host tcp://127.0.0.1:8080

  # Serve over a Unix socket (default)
  crush server --host unix:///tmp/crush.sock

The API is unauthenticated, and whoever can connect can run commands as
you, so a TCP host must be a loopback address unless --allow-remote is
given.

While the server is running, browse the HTTP API docs at /v1/docs/
(e.g. http://127.0.0.1:8080/v1/docs/). The OpenAPI 3.1 spec is served
at /v1/docs/openapi.json.

The server keeps running until it is stopped (Ctrl+C, SIGTERM, or a
shutdown request), and its workspaces remain hosted after their clients
detach or exit. That supports headless workflows; delete a workspace
explicitly to close it. Unlike a server a client spawns on demand, one
started this way does not reap itself or its workspaces when idle.
`,
	RunE: func(cmd *cobra.Command, _ []string) error {
		spawned := takeSpawnedMarker()

		dataDir, err := cmd.Flags().GetString("data-dir")
		if err != nil {
			return fmt.Errorf("failed to get data directory: %v", err)
		}
		debug, err := cmd.Flags().GetBool("debug")
		if err != nil {
			return fmt.Errorf("failed to get debug flag: %v", err)
		}

		cfg, err := config.Load(commandContext(cmd), config.GlobalWorkspaceDir(), dataDir, debug)
		if err != nil {
			return fmt.Errorf("failed to load configuration: %v", err)
		}
		cfg.Config().Options.Experimental.ExportEnv()
		cfg.ExportEnvToProcess() // the global config's env block, as if the starting shell exported it

		hostURL, err := server.ParseHostURL(serverHost)
		if err != nil {
			return fmt.Errorf("invalid server host: %v", err)
		}
		if !serverAllowRemote {
			if err := server.CheckLoopback(commandContext(cmd), hostURL); err != nil {
				return err
			}
		}

		logFile := serverLogFile(hostURL)

		if term.IsTerminal(os.Stderr.Fd()) {
			crushlog.Setup(logFile, debug, os.Stderr)
		} else {
			crushlog.Setup(logFile, debug)
		}

		token := strings.TrimSpace(serverPairToken)
		if token == "" && serverPairFile != "" {
			token, err = pairing.Read(serverPairFile)
			if err != nil {
				return err
			}
		}
		tokenSource := "flag"
		if token == "" {
			var source string
			token, source = pairing.Resolve()
			tokenSource = source
		}

		srv := server.NewServer(cfg, hostURL.Scheme, hostURL.Host)
		srv.SetLogger(slog.Default())
		if !spawned {
			// Started explicitly: keep running when idle and keep hosted
			// workspaces open for headless work whose caller exits.
			srv.DisableIdleShutdown()
			srv.DisableWorkspaceAutoClose()
		}
		if token != "" {
			srv.SetPairToken(token)
			srv.SetPairPolicy(server.PairPolicy{
				Workspaces:   serverPairWorkspaces,
				ApprovalFile: serverApprovalFile,
			})
			slog.Info("Pairing required", "token_source", tokenSource,
				"scopes", pairing.ScopesOf(token).String(),
				"workspaces", len(serverPairWorkspaces))
		}
		slog.Info("Starting Star server...", "addr", serverHost)

		errch := make(chan error, 1)
		go func() {
			errch <- srv.ListenAndServe()
		}()

		if err = awaitStop(commandContext(cmd), srv, errch); err != nil {
			if !errors.Is(err, server.ErrServerClosed) {
				_ = srv.Close()
				slog.Error("Server error", "error", err)
				return fmt.Errorf("server error: %v", err)
			}
		}

		if errors.Is(err, server.ErrServerClosed) {
			return nil
		}

		// The signal already cancelled cmd.Context(); detach so the
		// shutdown gets its full budget instead of none.
		ctx, cancel := context.WithTimeout(context.WithoutCancel(commandContext(cmd)), 15*time.Second)
		defer cancel()

		slog.Info("Shutting down...")

		if err := srv.Shutdown(ctx); err != nil {
			slog.Error("Failed to shutdown server", "error", err)
			return fmt.Errorf("failed to shutdown server: %v", err)
		}

		return nil
	},
}

// takeSpawnedMarker reports whether a client spawned us and unsets the marker so children don't inherit it.
func takeSpawnedMarker() bool {
	spawned := os.Getenv(spawnedServerEnv) != ""
	_ = os.Unsetenv(spawnedServerEnv)
	return spawned
}

// awaitStop blocks until the root context is cancelled by a termination
// signal, returning nil, or the server stops on its own, returning its
// error. A server has no terminal to lose, so SIGHUP reloads config here
// instead of stopping it, and is ignored once a stop has begun.
func awaitStop(ctx context.Context, srv *server.Server, errch <-chan error) error {
	signal.Reset(syscall.SIGHUP)
	hupch := make(chan os.Signal, 1)
	signal.Notify(hupch, syscall.SIGHUP)
	defer signal.Stop(hupch)

	for {
		select {
		case <-hupch:
			slog.Info("Received SIGHUP, reloading config...")
			reloadCtx, cancel := context.WithTimeout(ctx, 30*time.Second)
			if err := srv.ReloadConfig(reloadCtx); err != nil {
				slog.Error("Failed to reload config", "error", err)
			}
			cancel()
		case <-ctx.Done():
			// On its own, the deferred Stop would give SIGHUP back its
			// default action, and a late one (the terminal closing after
			// Ctrl+C, say) would kill the process mid-shutdown.
			signal.Ignore(syscall.SIGHUP)
			slog.Info("Received termination signal...")
			return nil
		case err := <-errch:
			return err
		}
	}
}
