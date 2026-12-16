package cmd

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"strings"
	"time"

	"charm.land/lipgloss/v2"
	"charm.land/tone"
	"github.com/charmbracelet/crush/internal/config"
	"github.com/charmbracelet/crush/internal/event"
	"github.com/charmbracelet/crush/internal/search"
	"github.com/charmbracelet/crush/internal/session"
	"github.com/charmbracelet/x/ansi"
	"github.com/charmbracelet/x/term"
	"github.com/dustin/go-humanize"
	"github.com/spf13/cobra"
)

// Search defaults. The list is short on purpose: a few good matches beat a
// thousand rows. --limit shows more.
const (
	defaultSearchLimit = 8
	// searchFetchLimit is how many ranked hits a search may carry, so the
	// command knows how many more there are without searching again.
	searchFetchLimit = 200
)

var (
	sessionSearchJSON    bool
	sessionSearchLimit   int
	sessionSearchIn      string
	sessionSearchAll     bool
	sessionSearchSince   string
	sessionSearchSource  string
	sessionSearchProject string
)

var sessionSearchCmd = &cobra.Command{
	Use:   "search <words...>",
	Short: "Search the words of every session",
	Long: `Find the session where something was said.

Every session on this machine is searched: your own messages, the agent's
answers, the commands that ran and what they printed. The best match comes
first: a whole-phrase match, then a session with all your words, then one with
some of them, and a word in your own message counts more than a word buried in
tool output. Weak matches are left out instead of padding the list, and common
words are ignored so they cannot flood it.

Each hit shows the session, when it was said, which part of the session matched
(your message, agent answer, command, tool output, reasoning or title), and one
line of the matching text. A hit from a long tool output is labelled, so you
know what you are looking at before opening it.

Filters are words too, so they work here and in the search box of the app:

  since:today    since:week    since:month    since:24h    since:2026-12-01
  source:local   source:cloud  source:all
  project:star

Star keeps one database per project. Searching local and cloud sessions
together searches every project on this machine and labels each hit with its
project. --all asks for the same when only local sessions are searched.

Cloud sessions come from the signed-in GenLabs account: the command asks the
account API's cloud session search and puts those hits in the same ranked list.
The rows say "cloud message" and name the cloud project. A machine that is not
signed in says so in one line instead of an empty result. A cloud hit opens
read-only with ` + "`star session show <thread-id>`" + `.

Open a local hit with ` + "`star --session <hash>`" + `, or press Enter on any hit in
the search box of the TUI. Use --json for machine-readable output, which Star
Desktop reads.`,
	Example: `
# Find the session where the migration was discussed
star session search migration

# The same, but only last week's work
star session search migration since:week

# Every project, as JSON
star session search deploy --all --json

# A typo is tolerated, and a half-typed word still finds the session
star session search migratoin
  `,
	Args: cobra.ArbitraryArgs,
	RunE: runSessionSearch,
}

func init() {
	sessionSearchCmd.Flags().BoolVar(&sessionSearchJSON, "json", false, "output in JSON format")
	sessionSearchCmd.Flags().IntVar(&sessionSearchLimit, "limit", defaultSearchLimit, "how many hits to show")
	sessionSearchCmd.Flags().StringVar(&sessionSearchIn, "in", "", "search only inside this session")
	sessionSearchCmd.Flags().BoolVar(&sessionSearchAll, "all", false, "search every project on this machine, not just this one")
	sessionSearchCmd.Flags().StringVar(&sessionSearchSince, "since", "", "only hits newer than this: today, week, month, 24h or 2026-12-01")
	sessionSearchCmd.Flags().StringVar(&sessionSearchSource, "source", "all", "which sessions to search: local, cloud or all")
	sessionSearchCmd.Flags().StringVar(&sessionSearchProject, "project", "", "only projects whose path contains this text (with --all)")
	sessionCmd.AddCommand(sessionSearchCmd)
}

func runSessionSearch(cmd *cobra.Command, args []string) error {
	event.SetNonInteractive(true)

	now := time.Now()
	query := strings.Join(args, " ")
	parsed := search.ParseQuery(query, now)

	// No words at all is not an error: say what this can do.
	if parsed.Text == "" && parsed.Since == 0 && parsed.Project == "" {
		if sessionSearchJSON {
			return json.NewEncoder(cmd.OutOrStdout()).Encode(sessionSearchResult{
				Query: "",
				Hits:  []sessionSearchHit{},
				Cloud: sessionCloudStatus(),
			})
		}
		printSearchGuidance(cmd.OutOrStdout())
		return nil
	}

	opts := search.SearchOpts{
		SessionID: sessionSearchIn,
		Limit:     searchFetchLimit,
	}
	if sessionSearchSince != "" {
		since, ok := search.ParseSince(sessionSearchSince, now)
		if !ok {
			return fmt.Errorf("cannot read --since %q: use today, week, month, 24h or 2026-12-01", sessionSearchSince)
		}
		opts.Since = since
	}
	sources, ok := search.ParseSources(sessionSearchSource)
	if !ok {
		return fmt.Errorf("cannot read --source %q: use local, cloud or all", sessionSearchSource)
	}
	opts.Sources = sources

	projectFilter := parsed.Project
	if sessionSearchProject != "" {
		projectFilter = sessionSearchProject
	}

	start := time.Now()
	response, err := runSearch(ctxOr(cmd), cmd, parsed.Raw, opts, projectFilter)
	if err != nil {
		return err
	}
	elapsed := time.Since(start)
	results := response.Results

	// Every word being a common word is a fact worth saying, not an empty
	// list that reads like "nothing matched".
	allCommon := response.AllCommon && len(results) == 0

	shown := results
	more := 0
	if len(shown) > sessionSearchLimit {
		more = len(shown) - sessionSearchLimit
		shown = shown[:sessionSearchLimit]
	}

	sessions := make(map[string]struct{}, len(results))
	for _, r := range results {
		sessions[r.SessionID] = struct{}{}
	}
	resume := ""
	if len(results) > 0 {
		if results[0].Source == search.SourceCloud {
			resume = "star session show " + results[0].SessionID
		} else {
			resume = "star --session " + session.HashID(results[0].SessionID)[:7]
		}
	}

	out := cmd.OutOrStdout()
	cloudStatus := sessionSearchCloud{
		Status: response.Cloud.Status,
		Detail: response.Cloud.Detail,
		Route:  response.Cloud.Route,
	}

	if sessionSearchJSON {
		payload := sessionSearchResult{
			Query:     query,
			Hits:      make([]sessionSearchHit, 0, len(shown)),
			Sessions:  len(sessions),
			Total:     len(results),
			More:      more,
			ElapsedMS: elapsed.Milliseconds(),
			Resume:    resume,
			AllCommon: allCommon,
			Filters: sessionSearchFilters{
				Since:   search.SinceValue(max(parsed.Since, opts.Since)),
				Source:  strings.Join(sources, ","),
				Project: projectFilter,
			},
			Cloud: cloudStatus,
		}
		for _, r := range shown {
			payload.Hits = append(payload.Hits, sessionSearchHit{
				ID:        session.HashID(r.SessionID)[:7],
				UUID:      r.SessionID,
				Title:     r.SessionTitle,
				Time:      hitTime(r.Time),
				Ago:       hitAgo(r.Time),
				Kind:      r.Kind,
				Source:    r.Source,
				Part:      r.Part,
				PartLabel: r.PartLabel,
				Role:      r.Role,
				MessageID: r.MessageID,
				Project:   r.Project,
				Excerpt:   search.PlainSnippet(r.Snippet),
				Snippet:   r.Snippet,
				Score:     r.Rank,
			})
		}
		enc := json.NewEncoder(out)
		enc.SetEscapeHTML(false)
		return enc.Encode(payload)
	}

	width := sessionOutputWidth
	if tw, _, err := term.GetSize(os.Stdout.Fd()); err == nil && tw > 0 {
		width = tw
	}

	hashStyle := lipgloss.NewStyle().Foreground(tone.Malibu)
	dimStyle := lipgloss.NewStyle().Foreground(tone.Damson)
	markStyle := lipgloss.NewStyle().Bold(true).Foreground(tone.Guac)
	titleStyle := lipgloss.NewStyle().Bold(true)

	switch {
	case allCommon:
		fmt.Fprintf(out, "Every word in %q is a common word, so nothing was searched.\n", parsed.Text)
		fmt.Fprintln(out, "Add a word that carries meaning, like a name, a file or an error.")
	case len(results) == 0:
		fmt.Fprintf(out, "No session matches %q.\n", parsed.Text)
		fmt.Fprintln(out, "Try fewer words, or a word you remember from the message.")
	default:
		fmt.Fprintf(out, "%d %s in %d %s for %q (%d ms)\n\n",
			len(shown), pluralCount(len(shown), "match", "matches"),
			len(sessions), pluralCount(len(sessions), "session", "sessions"),
			parsed.Text, elapsed.Milliseconds())

		for _, r := range shown {
			hash := session.HashID(r.SessionID)[:7]
			title := strings.ReplaceAll(r.SessionTitle, "\n", " ")
			if title == "" {
				title = "(untitled session)"
			}
			when := hitAgo(r.Time)
			project := ""
			if r.Project != "" {
				project = " · " + r.Project
			}
			titleWidth := max(width-30-len(project), 20)
			fmt.Fprintf(out, "  %s  %s  %s%s\n",
				hashStyle.Render(hash),
				dimStyle.Render(fmt.Sprintf("%-12s", when)),
				titleStyle.Render(ansi.Truncate(title, titleWidth, "…")),
				dimStyle.Render(project),
			)
			label := fmt.Sprintf("%-13s", r.PartLabel)
			excerpt := renderMarked(search.PlainSnippet(r.Snippet), markStyle)
			excerpt = ansi.Truncate(excerpt, max(width-18, 20), "…")
			fmt.Fprintf(out, "    %s  %s\n", dimStyle.Render(label), excerpt)
		}
		fmt.Fprintln(out)
		if more > 0 {
			fmt.Fprintf(out, "%d more %s. Add --limit %d to see them.\n",
				more, pluralCount(more, "match", "matches"), len(results))
		}
	}

	if cloudStatus.Detail != "" {
		fmt.Fprintln(out, dimStyle.Render(cloudStatus.Detail))
	}
	if resume != "" {
		fmt.Fprintf(out, "Open the best match with: %s\n", hashStyle.Render(resume))
	}
	return nil
}

// runSearch searches this machine's local sessions and the account's cloud
// sessions, then returns one ranked list. Local and cloud together cover every
// project; --all asks for the same when only local sessions are searched.
func runSearch(ctx context.Context, cmd *cobra.Command, query string, opts search.SearchOpts, projectFilter string) (search.Response, error) {
	dataDir, _ := cmd.Flags().GetString("data-dir")
	cwd, err := ResolveCwd(cmd)
	if err != nil {
		return search.Response{}, err
	}
	cfg, err := config.Init(ctx, cwd, dataDir, false)
	if err != nil {
		return search.Response{}, fmt.Errorf("failed to initialize config: %w", err)
	}
	if dataDir == "" {
		dataDir = cfg.Config().Options.DataDirectory
	}
	parsed := search.ParseQuery(query, time.Now())
	sources := parsed.Sources
	if sources == nil {
		sources = opts.Sources
	}
	allProjects := sessionSearchAll || (len(sources) >= 2 && parsed.WantsLocal() && containsCloud(sources))
	return search.Run(ctx, search.Request{
		Query:          query,
		Opts:           opts,
		Project:        projectFilter,
		AllProjects:    allProjects,
		CurrentDir:     cwd,
		CurrentDataDir: dataDir,
		Now:            time.Now(),
	})
}

// containsCloud reports whether a source list includes cloud sessions.
func containsCloud(sources []string) bool {
	for _, s := range sources {
		if s == search.SourceCloud {
			return true
		}
	}
	return false
}

// printSearchGuidance explains the search when there is nothing to search for.
func printSearchGuidance(out interface{ Write([]byte) (int, error) }) {
	fmt.Fprintln(out, "Tell Star what to look for.")
	fmt.Fprintln(out)
	fmt.Fprintln(out, "  star session search migration")
	fmt.Fprintln(out, "  star session search \"happy path\" since:week")
	fmt.Fprintln(out, "  star session search deploy --all --source local")
	fmt.Fprintln(out)
	fmt.Fprintln(out, "The words of your messages, the agent's answers and the commands it ran are all searched.")
	fmt.Fprintln(out, "Filters are words too: since:week, source:cloud, project:<name>.")
}

// sessionCloudStatus says what an empty query did about cloud sessions: it
// did not search them.
func sessionCloudStatus() sessionSearchCloud {
	return sessionSearchCloud{Status: search.CloudSkipped}
}

// renderMarked draws a snippet with its `{{` `}}` match markers replaced by
// styling, so the words that matched stand out in the terminal.
func renderMarked(snippet string, style lipgloss.Style) string {
	var b strings.Builder
	for {
		open := strings.Index(snippet, "{{")
		if open < 0 {
			b.WriteString(snippet)
			break
		}
		closeIdx := strings.Index(snippet[open:], "}}")
		if closeIdx < 0 {
			b.WriteString(snippet)
			break
		}
		closeIdx += open
		b.WriteString(snippet[:open])
		b.WriteString(style.Render(snippet[open+2 : closeIdx]))
		snippet = snippet[closeIdx+2:]
	}
	return b.String()
}

func pluralCount(n int, one, many string) string {
	if n == 1 {
		return one
	}
	return many
}

// hitTime formats a hit's Unix time for output, in the machine's local zone.
func hitTime(unix int64) string {
	if unix <= 0 {
		return "unknown time   "
	}
	return time.Unix(unix, 0).Format("2006-01-02 15:04")
}

// hitAgo is the short form of a hit's age, which a person scans faster than a
// date.
func hitAgo(unix int64) string {
	if unix <= 0 {
		return "unknown"
	}
	return humanize.Time(time.Unix(unix, 0))
}

// ctxOr is the command's context, or a fresh one when it has none.
func ctxOr(cmd *cobra.Command) context.Context {
	if cmd.Context() != nil {
		return cmd.Context()
	}
	return context.Background()
}

// sessionSearchHit is one hit in the JSON output. Star Desktop reads this
// shape through the same `star` binary the app already drives, so the ranking,
// the labels and the snippet come from one place.
type sessionSearchHit struct {
	ID        string  `json:"id"`
	UUID      string  `json:"uuid"`
	Title     string  `json:"title"`
	Time      string  `json:"time"`
	Ago       string  `json:"ago"`
	Kind      string  `json:"kind"`
	Source    string  `json:"source"`
	Part      string  `json:"part"`
	PartLabel string  `json:"part_label"`
	Role      string  `json:"role,omitempty"`
	MessageID string  `json:"message_uuid,omitempty"`
	Project   string  `json:"project,omitempty"`
	Excerpt   string  `json:"excerpt"`
	Snippet   string  `json:"snippet"`
	Score     float64 `json:"score"`
}

// sessionSearchCloud says what the cloud half of the search did. "unavailable"
// means it was not searched, and Detail says why in one line.
type sessionSearchCloud struct {
	Status string `json:"status"`
	Detail string `json:"detail"`
	Route  string `json:"route,omitempty"`
}

// sessionSearchFilters echoes the filters that narrowed the search, so a
// client can show them.
type sessionSearchFilters struct {
	Since   string `json:"since,omitempty"`
	Source  string `json:"source,omitempty"`
	Project string `json:"project,omitempty"`
}

type sessionSearchResult struct {
	Query string             `json:"query"`
	Hits  []sessionSearchHit `json:"hits"`
	// Sessions is how many distinct sessions the hits come from.
	Sessions int `json:"sessions"`
	// Total is how many good matches there are; Hits is the page shown.
	Total int `json:"total"`
	// More is how many further matches there are; raise the limit to see them.
	More int `json:"more"`
	// AllCommon says every word was a common word, so nothing was searched.
	AllCommon bool                 `json:"all_common,omitempty"`
	ElapsedMS int64                `json:"elapsed_ms"`
	Resume    string               `json:"resume,omitempty"`
	Filters   sessionSearchFilters `json:"filters"`
	Cloud     sessionSearchCloud   `json:"cloud"`
}
