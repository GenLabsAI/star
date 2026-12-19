package cmd

import (
	"context"
	"fmt"
	"os"
	"strings"

	"github.com/charmbracelet/crush/internal/cloud"
	"github.com/charmbracelet/crush/internal/threads"
	"github.com/spf13/cobra"
)

// teamsCmd holds the terminal commands for teams (GenLabsAI/star#105):
// see your teams and their projects, make a team, make an invite link,
// and accept an invite link. In the TUI, /teams shows the same teams and
// opens a team thread in the normal chat view.

var teamsCmd = &cobra.Command{
	Use:   "teams",
	Short: "Work with your teams and shared threads",
	Long: `Work with the teams your Star account belongs to.

  star teams list                    # your teams
  star teams create <name>           # make a new team
  star teams projects <team id>      # projects linked to a team
  star teams threads <team id>       # shared threads in a team
  star teams invite <team id> [role] # make an invite link (member or admin)
  star teams accept <link or token>  # join a team with an invite link`,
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
		teams, err := client.Teams(cmd.Context())
		if err != nil {
			return err
		}
		if len(teams) == 0 {
			fmt.Fprintln(cmd.OutOrStdout(), "You are not in a team yet.")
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

var teamsCreateCmd = &cobra.Command{
	Use:   "create <name>",
	Short: "Make a new team",
	Args:  cobra.ExactArgs(1),
	RunE: func(cmd *cobra.Command, args []string) error {
		client, err := teamsClient()
		if err != nil {
			return err
		}
		team, err := client.CreateTeam(cmd.Context(), args[0])
		if err != nil {
			return err
		}
		fmt.Fprintf(cmd.OutOrStdout(), "Made team %s (%s)\n", team.Name, team.ID)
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
		projects, err := client.TeamProjects(cmd.Context(), args[0])
		if err != nil {
			return err
		}
		if len(projects) == 0 {
			fmt.Fprintln(cmd.OutOrStdout(), "This team has no projects yet.")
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
		list, err := client.TeamThreads(cmd.Context(), args[0])
		if err != nil {
			return err
		}
		if len(list) == 0 {
			fmt.Fprintln(cmd.OutOrStdout(), "This team has no threads yet.")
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

var teamsInviteCmd = &cobra.Command{
	Use:   "invite <team id> [role]",
	Short: "Make an invite link for a team",
	Args:  cobra.RangeArgs(1, 2),
	RunE: func(cmd *cobra.Command, args []string) error {
		client, err := teamsClient()
		if err != nil {
			return err
		}
		role := threads.RoleMember
		if len(args) > 1 {
			role = args[1]
		}
		invite, err := client.CreateTeamInvite(context.Background(), args[0], role)
		if err != nil {
			return err
		}
		fmt.Fprintf(cmd.OutOrStdout(), "Invite link: %s\n", invite.Link(client.BaseURL()))
		fmt.Fprintf(cmd.OutOrStdout(), "Accept it with: star teams accept %s\n", invite.Token)
		return nil
	},
}

var teamsAcceptCmd = &cobra.Command{
	Use:   "accept <link or token>",
	Short: "Join a team with an invite link",
	Args:  cobra.ExactArgs(1),
	RunE: func(cmd *cobra.Command, args []string) error {
		client, err := teamsClient()
		if err != nil {
			return err
		}
		accepted, err := client.AcceptTeamInvite(cmd.Context(), args[0])
		if err != nil {
			return err
		}
		name := accepted.Team.Name
		if name == "" {
			name = accepted.Team.ID
		}
		role := accepted.Role
		if role == "" {
			role = threads.RoleMember
		}
		fmt.Fprintf(cmd.OutOrStdout(), "Joined team %s as %s\n", name, role)
		return nil
	},
}

func init() {
	teamsCmd.AddCommand(
		teamsListCmd,
		teamsCreateCmd,
		teamsProjectsCmd,
		teamsThreadsCmd,
		teamsInviteCmd,
		teamsAcceptCmd,
	)
}
