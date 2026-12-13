package cmd

import (
	"context"
	"database/sql"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"charm.land/lipgloss/v2"
	"charm.land/tone"
	"github.com/charmbracelet/crush/internal/cloud"
	"github.com/charmbracelet/crush/internal/config"
	"github.com/charmbracelet/crush/internal/db"
	"github.com/charmbracelet/crush/internal/event"
	"github.com/charmbracelet/crush/internal/message"
	"github.com/charmbracelet/crush/internal/projects"
	"github.com/charmbracelet/crush/internal/search"
	"github.com/charmbracelet/crush/internal/session"
	"github.com/charmbracelet/x/ansi"
	"github.com/charmbracelet/x/term"
	"github.com/spf13/cobra"
)

var (
	sessionSearchJSON  bool
	sessionSearchLimit int
	sessionSearchIn    string
	sessionSearchAll   bool
)

var sessionSearchCmd = &cobra.Command{
	Use:   "search <words...>",
	Short: "Search the titles and text of every session",
	Long: `Search every session on this machine in one list.

A hit is either a session whose title matches or a message whose text matches.
Each hit shows the session it came from, the time, and one line of context
around the match. Message text comes from the SQLite full-text index, so a
search is one indexed query, not a read of every transcript.

Cloud sessions are not searched yet: the account API has no call that lists an
account's cloud sessions by text. The command says so in one line instead of
showing an empty result. Cloud turns run from this machine already write into
this database, so those sessions are found here.

Star keeps one database per project. --all searches this machine's own database
and every project it has opened, newest hit first, so a session from another
project is not missed.

Open a hit with ` + "`star --session <hash>`" + `, or press Enter on it in the
search dialog of the TUI. Use --json for machine-readable output.`,
	Example: `
# Find the session where the migration was discussed
star session search migration

# Limit the search to one session, as JSON
star session search migration --in 1a2b3c4d --json
  `,
	Args: cobra.MinimumNArgs(1),
	RunE: runSessionSearch,
}

func init() {
	sessionSearchCmd.Flags().BoolVar(&sessionSearchJSON, "json", false, "output in JSON format")
	sessionSearchCmd.Flags().IntVar(&sessionSearchLimit, "limit", 50, "maximum hits to return")
	sessionSearchCmd.Flags().StringVar(&sessionSearchIn, "in", "", "search only inside this session")
	sessionSearchCmd.Flags().BoolVar(&sessionSearchAll, "all", false, "search every project on this machine, not just this one")
	sessionCmd.AddCommand(sessionSearchCmd)
}

func runSessionSearch(cmd *cobra.Command, args []string) error {
	event.SetNonInteractive(true)

	query := strings.Join(args, " ")
	if strings.TrimSpace(query) == "" {
		return fmt.Errorf("a search needs at least one word")
	}

	ctx, conn, cleanup, err := localSearchDB(cmd)
	if err != nil {
		return err
	}
	defer cleanup()

	opts := search.SearchOpts{
		SessionID: sessionSearchIn,
		Limit:     sessionSearchLimit,
	}
	start := time.Now()
	results, err := search.NewService(conn, message.NewService(db.New(conn))).Search(ctx, query, opts)
	if err != nil {
		return fmt.Errorf("search failed: %w", err)
	}
	if sessionSearchAll {
		results, err = searchEveryProject(ctx, query, opts)
		if err != nil {
			return fmt.Errorf("search failed: %w", err)
		}
	}
	elapsed := time.Since(start)

	// The cloud half has no API call to make yet. Say so; never show an
	// empty cloud side as if nothing matched there.
	cloudLine := cloud.SessionSearchLine()
	cloudStatus := "unavailable"

	sessions := make(map[string]struct{}, len(results))
	for _, r := range results {
		sessions[r.SessionID] = struct{}{}
	}
	resume := ""
	if len(results) > 0 {
		resume = "star --session " + session.HashID(results[0].SessionID)[:7]
	}

	out := cmd.OutOrStdout()

	if sessionSearchJSON {
		payload := sessionSearchResult{
			Query:     query,
			Hits:      make([]sessionSearchHit, 0, len(results)),
			Sessions:  len(sessions),
			ElapsedMS: elapsed.Milliseconds(),
			Resume:    resume,
			Cloud: sessionSearchCloud{
				Status: cloudStatus,
				Detail: cloudLine,
				Route:  cloud.SessionSearchRoute,
			},
		}
		for _, r := range results {
			payload.Hits = append(payload.Hits, sessionSearchHit{
				ID:        session.HashID(r.SessionID)[:7],
				UUID:      r.SessionID,
				Title:     r.SessionTitle,
				Time:      hitTime(r.Time),
				Kind:      r.Kind,
				Source:    r.Source,
				Role:      r.Role,
				MessageID: r.MessageID,
				Excerpt:   plainSnippet(r.Snippet),
				Score:     r.Rank,
			})
		}
		enc := json.NewEncoder(out)
		enc.SetEscapeHTML(false)
		return enc.Encode(payload)
	}

	hashStyle := lipgloss.NewStyle().Foreground(tone.Malibu)
	dateStyle := lipgloss.NewStyle().Foreground(tone.Damson)
	roleStyle := lipgloss.NewStyle().Foreground(tone.Damson)

	width := sessionOutputWidth
	if tw, _, err := term.GetSize(os.Stdout.Fd()); err == nil && tw > 0 {
		width = tw
	}

	if len(results) == 0 {
		fmt.Fprintf(out, "No hits for %q in %d sessions on this machine (%d ms).\n",
			query, len(sessions), elapsed.Milliseconds())
	} else {
		fmt.Fprintf(out, "%d hits in %d sessions for %q (%d ms)\n\n",
			len(results), len(sessions), query, elapsed.Milliseconds())
		for _, r := range results {
			hash := session.HashID(r.SessionID)[:7]
			title := strings.ReplaceAll(r.SessionTitle, "\n", " ")
			when := hitTime(r.Time)
			fmt.Fprintf(out, "  %s  %s  %s\n",
				dateStyle.Render(when), hashStyle.Render(hash), ansi.Truncate(title, max(width-42, 10), "…"))
			label := r.Role
			if r.Kind == search.KindSession {
				label = "title"
			}
			if label == "" {
				label = "message"
			}
			excerpt := ansi.Truncate(plainSnippet(r.Snippet), max(width-12, 10), "…")
			fmt.Fprintf(out, "    %s  %s\n", roleStyle.Render(fmt.Sprintf("%-7s", label)), excerpt)
		}
		fmt.Fprintln(out)
	}

	fmt.Fprintln(out, cloudLine)
	if resume != "" {
		fmt.Fprintf(out, "Open the best hit with: %s\n", resume)
	}
	return nil
}

// hitTime formats a hit's Unix time for output, in the machine's local zone.
func hitTime(unix int64) string {
	if unix <= 0 {
		return "unknown time   "
	}
	return time.Unix(unix, 0).Format("2006-01-02 15:04")
}

// plainSnippet drops the `{{` `}}` match markers for plain output.
func plainSnippet(snippet string) string {
	snippet = strings.ReplaceAll(snippet, "{{", "")
	snippet = strings.ReplaceAll(snippet, "}}", "")
	return strings.Join(strings.Fields(snippet), " ")
}

// localSearchDB opens the project's database for a search.
//
// Search always reads the local database, even when a server is running: it is
// one read-only indexed query, and the server's API has no search call to
// forward to (ClientWorkspace.SearchMessages reports the same gap).
func localSearchDB(cmd *cobra.Command) (context.Context, *sql.DB, func(), error) {
	dataDir, _ := cmd.Flags().GetString("data-dir")
	ctx := cmd.Context()

	cwd, err := ResolveCwd(cmd)
	if err != nil {
		return nil, nil, nil, err
	}
	cfg, err := config.Init(ctx, cwd, dataDir, false)
	if err != nil {
		return nil, nil, nil, fmt.Errorf("failed to initialize config: %w", err)
	}
	if dataDir == "" {
		dataDir = cfg.Config().Options.DataDirectory
	}

	conn, err := db.Connect(ctx, dataDir)
	if err != nil {
		return nil, nil, nil, fmt.Errorf("failed to connect to database: %w", err)
	}
	return ctx, conn, func() { conn.Close() }, nil
}

// searchEveryProject searches this machine's own database and every project
// it has opened. Star keeps one database per project, so a session from a
// project that is not the current one is invisible without this. Results are
// merged newest first, which is the order a person scanning all their work
// expects.
func searchEveryProject(ctx context.Context, query string, opts search.SearchOpts) ([]search.Result, error) {
	dirs := make([]string, 0, 8)
	seen := make(map[string]struct{}, 8)
	addDir := func(dir string) {
		dir = strings.TrimSpace(dir)
		if dir == "" {
			return
		}
		key := dir
		if resolved, err := filepath.EvalSymlinks(dir); err == nil {
			key = resolved
		}
		if _, ok := seen[key]; ok {
			return
		}
		seen[key] = struct{}{}
		dirs = append(dirs, dir)
	}

	if cfg := config.GlobalConfigData(); cfg != "" {
		addDir(filepath.Dir(cfg))
	}
	if list, err := projects.Load(); err == nil {
		for _, project := range list.Projects {
			addDir(project.DataDir)
		}
	}

	var results []search.Result
	for _, dir := range dirs {
		// Never create a database just to search it.
		if _, err := os.Stat(filepath.Join(dir, "crush.db")); err != nil {
			continue
		}
		conn, err := db.Connect(ctx, dir)
		if err != nil {
			continue
		}
		found, err := search.NewService(conn, message.NewService(db.New(conn))).Search(ctx, query, opts)
		_ = conn.Close()
		if err != nil {
			continue
		}
		results = append(results, found...)
	}

	slices.SortStableFunc(results, func(a, b search.Result) int {
		switch {
		case a.Time > b.Time:
			return -1
		case a.Time < b.Time:
			return 1
		}
		return 0
	})
	if len(results) > opts.Limit {
		results = results[:opts.Limit]
	}
	return results, nil
}

// sessionSearchHit is one hit in the JSON output. Star Desktop reads this
// shape through the same `star` binary the app already drives.
type sessionSearchHit struct {
	ID        string  `json:"id"`
	UUID      string  `json:"uuid"`
	Title     string  `json:"title"`
	Time      string  `json:"time"`
	Kind      string  `json:"kind"`
	Source    string  `json:"source"`
	Role      string  `json:"role,omitempty"`
	MessageID string  `json:"message_uuid,omitempty"`
	Excerpt   string  `json:"excerpt"`
	Score     float64 `json:"score,omitempty"`
}

// sessionSearchCloud says what the cloud half of the search did. "unavailable"
// means it was not searched, and Detail says why in one line.
type sessionSearchCloud struct {
	Status string `json:"status"`
	Detail string `json:"detail"`
	Route  string `json:"route,omitempty"`
}

type sessionSearchResult struct {
	Query     string             `json:"query"`
	Hits      []sessionSearchHit `json:"hits"`
	Sessions  int                `json:"sessions"`
	ElapsedMS int64              `json:"elapsed_ms"`
	Resume    string             `json:"resume,omitempty"`
	Cloud     sessionSearchCloud `json:"cloud"`
}
