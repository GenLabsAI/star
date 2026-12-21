package cmd

import (
	"context"
	"encoding/json"
	"fmt"
	"path/filepath"
	"strings"
	"time"

	"github.com/charmbracelet/crush/internal/db"
	"github.com/charmbracelet/crush/internal/session"
	"github.com/charmbracelet/crush/internal/watchtower"
	"github.com/spf13/cobra"
)

// watchtowerCmd exposes the snapshot the terminal Watchtower screen draws.
// Star Desktop asks for the same JSON every two seconds, so both clients
// read the same rows, states and sort order from one implementation.
var watchtowerCmd = &cobra.Command{
	Use:   "watchtower",
	Short: "Show every agent running here and in the cloud",
	Long: `Show the same account-wide snapshot the terminal Watchtower screen uses.

  star watchtower          # a plain list of live and recent sessions
  star watchtower --json   # the full snapshot, as JSON for Star Desktop
  star watchtower --json --watch  # the same snapshot every two seconds`,
	Args: cobra.NoArgs,
	RunE: runWatchtower,
}

var (
	watchtowerJSON  bool
	watchtowerWatch bool
)

// watchtowerLocal adapts the local session store to the Watchtower service.
// A one-off command cannot see which sessions another Star process is
// running, so busy is false here; account run state still marks a thread
// running or waiting.
type watchtowerLocal struct {
	sessions session.Service
}

func (l watchtowerLocal) ListSessions(ctx context.Context) ([]session.Session, error) {
	return l.sessions.List(ctx)
}

func (l watchtowerLocal) Busy(string) bool { return false }

func runWatchtower(cmd *cobra.Command, _ []string) error {
	ctx := commandContext(cmd)
	_, dataDir, conn, err := openLocalDB(cmd, nil)
	if err != nil {
		return err
	}
	defer conn.Close()

	sessions := session.NewService(db.New(conn), conn)
	defer sessions.Close()

	service := watchtower.New(
		watchtower.AccountFromEnv(),
		watchtowerLocal{sessions: sessions},
		"",
		filepath.Join(dataDir, "threads"),
		filepath.Join(dataDir, "watchtower-seen.json"),
	)
	if watchtowerJSON && watchtowerWatch {
		// One long-lived snapshot stream lets the service keep its transcript
		// cache and fetch cursor, the same way the terminal screen does. Star
		// Desktop reads one JSON line per tick.
		encoder := json.NewEncoder(cmd.OutOrStdout())
		encoder.SetEscapeHTML(false)
		for {
			if err := encoder.Encode(service.Refresh(ctx)); err != nil {
				return err
			}
			timer := time.NewTimer(2 * time.Second)
			select {
			case <-ctx.Done():
				timer.Stop()
				return nil
			case <-timer.C:
			}
		}
	}
	snap := service.Refresh(ctx)
	if watchtowerJSON {
		encoder := json.NewEncoder(cmd.OutOrStdout())
		encoder.SetEscapeHTML(false)
		return encoder.Encode(snap)
	}

	out := cmd.OutOrStdout()
	if len(snap.Sessions) == 0 {
		if !snap.SignedIn {
			fmt.Fprintln(out, "Nothing is running right now. This machine only; sign in to see cloud agents too.")
		} else {
			fmt.Fprintln(out, "Nothing is running right now.")
		}
	} else {
		for _, row := range snap.Sessions {
			line := fmt.Sprintf("%-14s %s", strings.ToUpper(string(row.State)), row.Title)
			if row.Model != "" {
				line += "  " + row.Model
			}
			if row.Machine != "" {
				line += "  " + row.Machine
			}
			fmt.Fprintln(out, line)
		}
	}
	if snap.AccountErr != "" {
		fmt.Fprintln(cmd.ErrOrStderr(), "Account records unavailable:", snap.AccountErr)
	}
	return nil
}

func init() {
	watchtowerCmd.Flags().BoolVar(&watchtowerJSON, "json", false, "Print the snapshot as JSON")
	watchtowerCmd.Flags().BoolVar(&watchtowerWatch, "watch", false, "Print a fresh JSON snapshot every two seconds")
}
