package cmd

import (
	"fmt"
	"os"
	"strings"

	"github.com/charmbracelet/crush/internal/cloud"
	"github.com/charmbracelet/crush/internal/threads"
	"github.com/spf13/cobra"
)

// teamsCmd holds the terminal commands for teams (GenLabsAI/star#105).
// All team management happens on the website at genlabs.dev/star. The
// terminal only reads the account's teams, projects and team threads.
// In the TUI, /teams shows the account's team threads and opens one in
// the normal chat view.

var teamsCmd = &cobra.Command{
	Use:   "teams",
	Short: "See your teams and shared threads",
	Long: `See the teams your Star account belongs to.

  star teams list                    # your teams
  star teams projects <team id>      # projects linked to a team
  star teams threads <team id>       # shared threads in a team

Manage teams, members and invites on the website at genlabs.dev/star.`,
}

func teamsClient() (*threads.Client, error) {
	sessionID := cloud.SessionCredential()
	apiKey := strings.TrimSpace(os.Getenv("DECA_API_KEY"))
	if sessionID == "" && apiKey == "" {
		return nil, fmt.Errorf("Teams need a sign-in: run `star login`, or set DECA_API_KEY")
	}
	baseURL := cloud.APIBaseURL()
	if strings.TrimSpace(baseURL) == "" {
		return nil, fmt.Errorf("Teams need the account API: set DECA_AGENT_API_BASE_URL")
	}
	return threads.NewClient(baseURL, sessionID, apiKey), nil
}

var teamsListCmd = &cobra.Command{
	Use:   "list",
	Short: "List your teams",
	Args:  cobra.NoArgs,
	RunE: func(cmd *cobra.Command, _ []string) error {
		client, err := teamsClient()
		if err != nil {
			return err
		}
		teams, err := client.Teams(commandContext(cmd))
		if err != nil {
			return err
		}
		if len(teams) == 0 {
			fmt.Fprintln(cmd.OutOrStdout(), "No teams yet. Manage teams on genlabs.dev/star.")
			return nil
		}
		for _, team := range teams {
			role := ""
			if team.Role != "" {
				role = " (" + team.Role + ")"
			}
			fmt.Fprintf(cmd.OutOrStdout(), "%s\t%s%s\n", team.ID, team.Name, role)
		}
		return nil
	},
}

var teamsProjectsCmd = &cobra.Command{
	Use:   "projects <team id>",
	Short: "List a team's projects",
	Args:  cobra.ExactArgs(1),
	RunE: func(cmd *cobra.Command, args []string) error {
		client, err := teamsClient()
		if err != nil {
			return err
		}
		projects, err := client.TeamProjects(commandContext(cmd), args[0])
		if err != nil {
			return err
		}
		if len(projects) == 0 {
			fmt.Fprintln(cmd.OutOrStdout(), "No projects linked to this team.")
			return nil
		}
		for _, project := range projects {
			fmt.Fprintln(cmd.OutOrStdout(), project.ProjectKey)
		}
		return nil
	},
}

var teamsThreadsCmd = &cobra.Command{
	Use:   "threads <team id>",
	Short: "List a team's shared threads",
	Args:  cobra.ExactArgs(1),
	RunE: func(cmd *cobra.Command, args []string) error {
		client, err := teamsClient()
		if err != nil {
			return err
		}
		list, err := client.TeamThreads(commandContext(cmd), args[0])
		if err != nil {
			return err
		}
		if len(list) == 0 {
			fmt.Fprintln(cmd.OutOrStdout(), "No team threads yet.")
			return nil
		}
		for _, thread := range list {
			title := strings.TrimSpace(thread.Title)
			if title == "" {
				title = "Team thread"
			}
			fmt.Fprintf(cmd.OutOrStdout(), "%s\t%s\t%s\n", thread.ID, thread.ProjectKey, title)
		}
		return nil
	},
}

func init() {
	teamsCmd.AddCommand(
		teamsListCmd,
		teamsProjectsCmd,
		teamsThreadsCmd,
	)
}
