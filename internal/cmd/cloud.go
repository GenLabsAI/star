package cmd

import (
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"github.com/charmbracelet/crush/internal/cloud"
	"github.com/charmbracelet/crush/internal/config"
	"github.com/spf13/cobra"
)

var cloudSessionJSON bool

var cloudCmd = &cobra.Command{
	Use:   "cloud",
	Short: "Hold a cloud session for the signed-in Star account",
	Long: `Work with the cloud machine your Star account runs turns on.

The desktop app's Cloud host uses this: it asks Star for one cloud session,
then hands that session to the run API. Nothing is guessed — a machine that is
not signed in gets the reason, not a session.

  star cloud session          # create or reuse this machine's cloud session
  star cloud session --json   # the same, as JSON for the desktop app`,
}

var cloudSessionCmd = &cobra.Command{
	Use:   "session",
	Short: "Create or reuse the cloud session for this account",
	Args:  cobra.NoArgs,
	RunE: func(cmd *cobra.Command, _ []string) error {
		opts, err := cloudOptions()
		if err != nil {
			return err
		}
		client := cloud.NewClient(opts.baseURL, opts.userToken, "")
		projectKey := ""
		if wd, err := os.Getwd(); err == nil {
			if repo, ok := cloud.DetectRepo(commandContext(cmd), wd); ok {
				projectKey = strings.ToLower(repo.Host + "/" + repo.FullName())
			}
		}
		info, err := client.CreateACPSessionWithInfo(commandContext(cmd), cloudChatID(), projectKey)
		if err != nil {
			return fmt.Errorf("Could not start a cloud session: %w", err)
		}
		id, relay, reused := info.SessionID, info.RelayURL, info.Reused
		if cloudSessionJSON {
			body, err := json.Marshal(cloudSessionResult{
				SessionID: id,
				RelayURL:  relay,
				Reused:    reused,
			})
			if err != nil {
				return err
			}
			fmt.Fprintln(cmd.OutOrStdout(), string(body))
			return nil
		}
		state := "started"
		if reused {
			state = "reused"
		}
		fmt.Fprintf(cmd.OutOrStdout(), "Cloud session %s (%s)\n", state, id)
		if relay != "" {
			fmt.Fprintf(cmd.OutOrStdout(), "Relay: %s\n", relay)
		}
		return nil
	},
}

// cloudSessionResult is what the desktop app reads from `--json`.
type cloudSessionResult struct {
	SessionID string `json:"session_id"`
	RelayURL  string `json:"relay_url,omitempty"`
	Reused    bool   `json:"reused"`
}

type cloudSettings struct {
	baseURL   string
	userToken string
}

// cloudOptions resolves the account credentials the cloud client needs. It
// fails with the one action that fixes it instead of sending a request the
// account API will refuse.
func cloudOptions() (cloudSettings, error) {
	settings := cloudSettings{
		baseURL:   cloud.APIBaseURL(),
		userToken: os.Getenv("DECA_API_KEY"),
	}
	if settings.baseURL == "" {
		return settings, fmt.Errorf("Cloud needs the account API: set DECA_AGENT_API_BASE_URL")
	}
	if strings.TrimSpace(settings.userToken) == "" && cloud.StoredSessionID() == "" {
		return settings, fmt.Errorf("Cloud needs a Star sign-in: run `star login`, or set DECA_API_KEY")
	}
	return settings, nil
}

// cloudChatID names the cloud session this machine holds. It is stable across
// launches so the account API can hand back the same session instead of a new
// machine each time.
func cloudChatID() string {
	return "star-desktop-" + machineID()
}

// machineID is a random per-install identifier, kept in the Star data
// directory next to the config. Random rather than hostname-derived: two
// machines with the same name must not share one cloud session.
func machineID() string {
	path := machineIDPath()
	if body, err := os.ReadFile(path); err == nil {
		if id := strings.TrimSpace(string(body)); id != "" {
			return id
		}
	}
	buf := make([]byte, 8)
	if _, err := rand.Read(buf); err != nil {
		return "local"
	}
	id := hex.EncodeToString(buf)
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err == nil {
		_ = os.WriteFile(path, []byte(id+"\n"), 0o600)
	}
	return id
}

// machineIDPath sits beside the Star config, so it follows the same data
// directory as every other per-install file.
func machineIDPath() string {
	return filepath.Join(filepath.Dir(config.GlobalConfigData()), "cloud-machine-id")
}

func init() {
	cloudSessionCmd.Flags().BoolVar(&cloudSessionJSON, "json", false, "Print the session as JSON")
	cloudCmd.AddCommand(cloudSessionCmd)
}
