package cmd

import (
	"context"
	"encoding/json"
	"fmt"
	"time"

	"github.com/charmbracelet/crush/internal/cloud"
	"github.com/charmbracelet/crush/internal/credits"
	"github.com/spf13/cobra"
)

var creditsJSON bool

var creditsCmd = &cobra.Command{
	Use:   "credits",
	Short: "Show the credits left on the signed-in Star account",
	Long: `Show the credits left on the signed-in Star account.

Credits are the unit the account bills in: $1 is 1000 credits. Star reads
the balance from the account API, which reads the same ledger the model
gateway charges against, so the number is the account's own and never an
estimate.

  star credits          # one line: the balance, or why it is unknown
  star credits --json   # the same as JSON, for Star Desktop

The command never fails the shell: an unreadable balance prints why it is
unknown and exits 0, so a missing balance can never block a run.`,
	Args: cobra.NoArgs,
	RunE: func(cmd *cobra.Command, _ []string) error {
		ctx, cancel := context.WithTimeout(cmd.Context(), 15*time.Second)
		defer cancel()

		apiKey, sessionID := credits.Credentials()
		left, err := credits.Fetch(ctx, cloud.APIBaseURL(), apiKey, sessionID)

		out := cmd.OutOrStdout()
		if creditsJSON {
			var body creditsResult
			if err != nil {
				body = creditsResult{Known: false, Reason: credits.Reason(err)}
			} else {
				body = creditsResult{Known: true, Credits: &left}
			}
			encoded, marshalErr := json.Marshal(body)
			if marshalErr != nil {
				return marshalErr
			}
			fmt.Fprintln(out, string(encoded))
			return nil
		}

		if err != nil {
			fmt.Fprintf(out, "Credits unknown: %s.\n", credits.Reason(err))
			return nil
		}
		fmt.Fprintf(out, "%s credits left\n", credits.Format(left))
		return nil
	},
}

// creditsResult is what `--json` prints. It is the contract Star Desktop
// reads, so the field names and the two shapes are fixed.
type creditsResult struct {
	Credits *float64 `json:"credits,omitempty"`
	Known   bool     `json:"known"`
	Reason  string   `json:"reason,omitempty"`
}

func init() {
	creditsCmd.Flags().BoolVar(&creditsJSON, "json", false, "Print the balance as JSON for Star Desktop")
	rootCmd.AddCommand(creditsCmd)
}
