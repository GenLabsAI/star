package cmd

import (
	"encoding/json"
	"fmt"
	"os"
	"strings"

	"github.com/charmbracelet/crush/internal/backfill"
	"github.com/charmbracelet/crush/internal/cloud"
	"github.com/charmbracelet/crush/internal/db"
	"github.com/charmbracelet/crush/internal/memory"
	"github.com/charmbracelet/crush/internal/threads"
	"github.com/spf13/cobra"
)

var (
	accountBackfillDryRun bool
	accountBackfillJSON   bool
)

var accountCmd = &cobra.Command{
	Use:   "account",
	Short: "Work with the Star account on this machine",
	Long: `Work with the signed-in Star account.

  star account backfill            # copy local sessions and memory notes to the account
  star account backfill --dry-run  # show what would be copied; send nothing

Backfill is one-time and safe to run again: it keeps a local record of what
was copied, so a second run creates no duplicate threads, messages, runs or
notes. Local copies are never changed or deleted.`,
}

var accountBackfillCmd = &cobra.Command{
	Use:   "backfill",
	Short: "Copy local sessions, messages and memory notes to your account once",
	Long: `Copy existing local Star sessions, their messages and turns, and local
memory notes into your account.

Threads and messages go to account threads, each turn becomes an account run,
and memory notes go to account memory notes. A folder with no git remote is
supported too.

Nothing is uploaded until you run this command, and nothing runs at start.
The first run keeps a local record of each copied item. A second run skips
those items and creates no duplicate threads, messages, runs or notes. Local
sessions, messages and note files stay exactly where they are.

  star account backfill --dry-run  # show counts first, send nothing
  star account backfill            # copy now`,
	Args: cobra.NoArgs,
	RunE: runAccountBackfill,
}

func init() {
	accountBackfillCmd.Flags().BoolVar(&accountBackfillDryRun, "dry-run", false, "Show counts for what would be copied without uploading")
	accountBackfillCmd.Flags().BoolVar(&accountBackfillJSON, "json", false, "Print the result as JSON")
	accountCmd.AddCommand(accountBackfillCmd)
}

func runAccountBackfill(cmd *cobra.Command, _ []string) error {
	ctx := cmd.Context()
	cfg, dataDir, conn, err := openLocalDB(cmd, nil)
	if err != nil {
		return err
	}
	defer func() { _ = db.Release(dataDir) }()
	projectDir := cfg.WorkingDir()

	var threadsClient *threads.Client
	var memoryClient *memory.RemoteClient
	sessionID := cloud.SessionCredential()
	apiKey := strings.TrimSpace(os.Getenv("DECA_API_KEY"))
	if !accountBackfillDryRun {
		if sessionID == "" && apiKey == "" {
			return fmt.Errorf("Account backfill needs a sign-in: run `star login`, or set DECA_API_KEY")
		}
		baseURL := cloud.APIBaseURL()
		if strings.TrimSpace(baseURL) == "" {
			return fmt.Errorf("Account backfill needs the account API: set DECA_AGENT_API_BASE_URL")
		}
		threadsClient = threads.NewClient(baseURL, sessionID, apiKey)
		token := apiKey
		if token == "" {
			token = sessionID
		}
		memoryClient = memory.NewRemoteClient(baseURL, token)
		memoryClient.SessionID = sessionID
	}

	machine, _ := os.Hostname()
	result, err := backfill.Run(ctx, conn, backfill.Options{
		DataDir:    dataDir,
		ProjectDir: projectDir,
		Machine:    machine,
		DryRun:     accountBackfillDryRun,
		Threads:    threadsClient,
		Memory:     memoryClient,
	})
	if err != nil {
		return err
	}
	if accountBackfillJSON {
		data, err := json.MarshalIndent(result, "", "  ")
		if err != nil {
			return err
		}
		fmt.Fprintln(cmd.OutOrStdout(), string(data))
		return nil
	}
	printAccountBackfill(cmd, result)
	return nil
}

func printAccountBackfill(cmd *cobra.Command, result backfill.Result) {
	out := cmd.OutOrStdout()
	fmt.Fprintf(out, "Sessions: %d local (%d to copy, %d already copied)\n", result.Sessions, result.SessionsToCopy, result.SessionsAlready)
	fmt.Fprintf(out, "Messages: %d local (%d to copy, %d already copied)\n", result.Messages, result.MessagesToCopy, result.MessagesAlready)
	fmt.Fprintf(out, "Turns (runs): %d local (%d to copy, %d already copied)\n", result.Turns, result.TurnsToCopy, result.TurnsAlready)
	fmt.Fprintf(out, "Memory notes: %d local (%d to copy, %d already copied)\n", result.Notes, result.NotesToCopy, result.NotesAlready)
	if result.DryRun {
		fmt.Fprintln(out, "Dry run: nothing was sent; local copies were not changed.")
		return
	}
	if result.CopiedSessions == 0 && result.CopiedMessages == 0 && result.CopiedRuns == 0 && result.CopiedNotes == 0 {
		fmt.Fprintln(out, "Everything local is already in your account. Nothing was sent.")
		return
	}
	fmt.Fprintf(out, "Copied to your account: %d sessions, %d messages, %d runs, %d memory notes.\n",
		result.CopiedSessions, result.CopiedMessages, result.CopiedRuns, result.CopiedNotes)
	fmt.Fprintln(out, "Local copies were not changed.")
}
