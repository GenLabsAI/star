package search

import (
	"context"
	"database/sql"
	"fmt"
	"math"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"time"

	"github.com/charmbracelet/crush/internal/cloud"
	"github.com/charmbracelet/crush/internal/db"
	"github.com/charmbracelet/crush/internal/message"
	"github.com/charmbracelet/crush/internal/projects"
)

// CloudStatus values a search reports for the cloud half.
const (
	// CloudOK means the account API answered the search.
	CloudOK = "ok"
	// CloudUnavailable means cloud sessions were asked for but this machine
	// cannot search them (not signed in).
	CloudUnavailable = "unavailable"
	// CloudError means the account API was asked and answered with an error.
	CloudError = "error"
	// CloudSkipped means the request did not include cloud sessions.
	CloudSkipped = "skipped"
)

// CloudStatus says what the cloud half of a search did, in one line a person
// can read and in a shape a client can print.
type CloudStatus struct {
	Status string `json:"status"`
	Detail string `json:"detail"`
	Route  string `json:"route,omitempty"`
}

// Response is one search over local and cloud sessions together.
type Response struct {
	Results []Result
	// Cloud says what the cloud half did; Status "ok" means the hits are in
	// Results alongside the local ones.
	Cloud CloudStatus
	// AllCommon reports that every word was a common word, so nothing was
	// searched.
	AllCommon bool
}

// Request is one search asked for by the command, the TUI or a client.
type Request struct {
	// Query is the raw query, filters included.
	Query string
	// Opts carries the limit, the session filter, the since bound and the
	// source list from the caller.
	Opts SearchOpts
	// Project narrows hits to a project whose name or key contains it.
	Project string
	// AllProjects searches every project on this machine, not only the
	// current one.
	AllProjects bool
	// CurrentDir and CurrentDataDir name the project the caller is in.
	CurrentDir     string
	CurrentDataDir string
	// Now is the clock used for since: filters; zero uses the real clock.
	Now time.Time
}

// Run searches this machine's sessions and the account's cloud sessions,
// merges the hits, drops duplicates and returns one ranked list. Local search
// is the same ranking every surface already uses; cloud hits come from the
// account API's GET /deca/v1/cloud/sessions.
func Run(ctx context.Context, req Request) (Response, error) {
	now := req.Now
	if now.IsZero() {
		now = time.Now()
	}
	q := ParseQuery(req.Query, now)
	if len(req.Opts.Sources) > 0 && q.Sources == nil {
		q.Sources = req.Opts.Sources
	}
	if q.Sources == nil {
		// No source word and no source flag means search everywhere: local
		// sessions and cloud sessions in one list.
		q.Sources = []string{SourceLocal, SourceCloud}
	}
	opts := req.Opts
	opts.Sources = q.Sources
	opts.Limit = clampLimit(opts.Limit)
	since := q.Since
	if opts.Since > since {
		since = opts.Since
	}

	projectFilter := strings.TrimSpace(req.Project)
	if projectFilter == "" {
		projectFilter = strings.TrimSpace(q.Project)
	}

	resp := Response{Results: []Result{}, Cloud: CloudStatus{Status: CloudSkipped}}
	if q.Empty() {
		resp.AllCommon = q.AllCommon
		return resp, nil
	}

	if q.WantsLocal() {
		local, err := searchLocal(ctx, req, q, opts, since, projectFilter)
		if err != nil {
			return Response{}, err
		}
		resp.Results = append(resp.Results, local...)
	}

	if q.WantsCloud() {
		cloudHits, status := searchCloud(ctx, q, opts, since, projectFilter)
		resp.Cloud = status
		resp.Results = append(resp.Results, cloudHits...)
	}

	resp.Results = mergeResults(resp.Results, opts.Limit)
	if len(resp.Results) == 0 {
		resp.AllCommon = q.AllCommon
	}
	return resp, nil
}

func clampLimit(limit int) int {
	if limit <= 0 {
		return defaultResultLimit
	}
	if limit > maxResultLimit {
		return maxResultLimit
	}
	return limit
}

// localTarget is one database to search: the project the caller is in, or
// another project this machine has opened before.
type localTarget struct {
	label   string
	dir     string
	conn    *sql.DB
	current bool
}

// searchLocal searches the current project's database and, when asked, every
// other project's database on this machine.
func searchLocal(ctx context.Context, req Request, _ Query, opts SearchOpts, since int64, projectFilter string) ([]Result, error) {
	targets, cleanup, err := localTargets(ctx, req)
	if err != nil {
		return nil, err
	}
	defer cleanup()

	localOpts := opts
	localOpts.Sources = []string{SourceLocal}
	localOpts.Since = since
	var results []Result
	for _, target := range targets {
		found, err := NewService(target.conn, message.NewService(db.New(target.conn))).Search(ctx, req.Query, localOpts)
		if err != nil {
			// One unreadable project must not hide the hits from the rest.
			if target.current {
				return nil, fmt.Errorf("search failed: %w", err)
			}
			continue
		}
		for _, r := range found {
			r.Project = target.label
			if projectFilter != "" && !strings.Contains(strings.ToLower(r.Project+" "+target.dir), strings.ToLower(projectFilter)) {
				continue
			}
			results = append(results, r)
		}
	}
	return results, nil
}

// localTargets opens the databases a search reads. It never creates a
// database just to search it.
func localTargets(ctx context.Context, req Request) ([]localTarget, func(), error) {
	dataDir := strings.TrimSpace(req.CurrentDataDir)
	if dataDir == "" {
		return nil, nil, fmt.Errorf("search needs the current project's data directory")
	}
	conn, err := db.Connect(ctx, dataDir)
	if err != nil {
		return nil, nil, fmt.Errorf("failed to connect to database: %w", err)
	}
	targets := []localTarget{{
		label:   projectName(req.CurrentDir),
		dir:     req.CurrentDir,
		conn:    conn,
		current: true,
	}}
	// Connect hands back the shared, reference-counted handle that the app
	// itself holds. Close would tear it down under the running UI; Release
	// drops only this search's reference.
	dirs := []string{dataDir}
	cleanup := func() {
		for _, dir := range dirs {
			_ = db.Release(dir)
		}
	}
	if !req.AllProjects {
		return targets, cleanup, nil
	}

	seen := map[string]struct{}{filepath.Clean(dataDir): {}}
	list, err := projects.Load()
	if err != nil {
		return targets, cleanup, nil
	}
	for _, project := range list.Projects {
		dir := filepath.Clean(project.DataDir)
		if _, ok := seen[dir]; ok {
			continue
		}
		seen[dir] = struct{}{}
		if _, err := os.Stat(filepath.Join(project.DataDir, "crush.db")); err != nil {
			continue
		}
		other, err := db.Connect(ctx, project.DataDir)
		if err != nil {
			continue
		}
		dirs = append(dirs, project.DataDir)
		targets = append(targets, localTarget{
			label: projectName(project.Path),
			dir:   project.Path,
			conn:  other,
		})
	}
	return targets, cleanup, nil
}

// projectName is the short name a hit shows for its project.
func projectName(path string) string {
	path = strings.TrimSpace(path)
	if path == "" {
		return ""
	}
	if base := filepath.Base(path); base != "." && base != string(filepath.Separator) {
		return base
	}
	return path
}

// cloudProjectName shortens a cloud project key such as
// github.com/genlabsai/star to the repository name the other rows show.
func cloudProjectName(key string) string {
	key = strings.TrimRight(strings.TrimSpace(key), "/")
	if key == "" {
		return ""
	}
	if i := strings.LastIndex(key, "/"); i >= 0 && i+1 < len(key) {
		return key[i+1:]
	}
	return key
}

// searchCloud asks the account API for the cloud sessions that match the
// query. A missing sign-in or a failed request is reported in the status, not
// as an error, so the local hits still show.
func searchCloud(ctx context.Context, q Query, opts SearchOpts, since int64, projectFilter string) ([]Result, CloudStatus) {
	if line := cloud.SessionSearchLine(); line != "" {
		return nil, CloudStatus{Status: CloudUnavailable, Detail: line, Route: cloud.SessionSearchRoute}
	}
	client := cloud.NewClient(cloud.APIBaseURL(), os.Getenv("DECA_API_KEY"), "")
	ctx, cancel := context.WithTimeout(ctx, 12*time.Second)
	defer cancel()

	request := cloud.SessionSearchOptions{
		Query:   q.Text,
		Limit:   opts.Limit,
		Project: projectFilter,
	}
	if since > 0 {
		request.Since = time.Unix(since, 0).UTC()
	}

	var results []Result
	cursor := ""
	// The account API accepts a page size from 1 to 100.
	const cloudPageMax = 100
	for page := 0; page < 5; page++ {
		request.Cursor = cursor
		request.Limit = max(1, min(cloudPageMax, opts.Limit-len(results)))
		pageResult, err := client.SearchSessions(ctx, request)
		if err != nil {
			return results, CloudStatus{
				Status: CloudError,
				Detail: "Cloud sessions: not searched — " + strings.TrimRight(err.Error(), ".\n ") + ".",
				Route:  cloud.SessionSearchRoute,
			}
		}
		for _, hit := range pageResult.Hits {
			if result, ok := cloudResult(hit, q, projectFilter); ok {
				results = append(results, result)
			}
		}
		if !pageResult.HasMore || pageResult.NextCursor == "" || len(results) >= opts.Limit {
			break
		}
		cursor = pageResult.NextCursor
	}
	return results, CloudStatus{Status: CloudOK}
}

// cloudResult maps one cloud hit to the shared result shape, so the terminal,
// the TUI and Star Desktop draw it the same way as a local hit.
func cloudResult(hit cloud.SessionHit, q Query, projectFilter string) (Result, bool) {
	sessionID := strings.TrimSpace(hit.ThreadID)
	if sessionID == "" {
		sessionID = strings.TrimSpace(hit.SessionID)
	}
	if sessionID == "" {
		return Result{}, false
	}
	if projectFilter != "" && !strings.Contains(strings.ToLower(hit.ProjectKey), strings.ToLower(projectFilter)) {
		return Result{}, false
	}
	text := sanitizeText(hit.Excerpt)
	if text == "" {
		return Result{}, false
	}
	marked := MarkSnippet(text, append([]string{q.Text}, q.Terms...))
	part := PartMessage
	if kind := strings.ToLower(strings.TrimSpace(hit.Kind)); kind == KindSession || kind == PartTitle {
		part = PartTitle
	}
	rank := hit.Score / 100
	if rank < MinScore {
		rank = MinScore
	}
	return Result{
		SessionID:    sessionID,
		SessionTitle: sanitizeText(hit.Title),
		MessageID:    fmt.Sprintf("cloud:%d", hit.Sequence),
		Kind:         KindMessage,
		Part:         part,
		PartLabel:    cloudPartLabel(part),
		Source:       SourceCloud,
		Project:      cloudProjectName(hit.ProjectKey),
		Snippet:      marked,
		Rank:         math.Round(rank*1000) / 1000,
		Time:         cloudTime(hit.Timestamp),
	}, true
}

// cloudPartLabel names the part of a cloud thread a hit came from. The API
// says only that the hit is in a message, so the row says so without guessing
// whether the logged-in user or the agent wrote it.
func cloudPartLabel(part string) string {
	if part == PartTitle {
		return PartLabel(PartTitle)
	}
	return "cloud text"
}

// cloudTime reads the timestamp the account API sends, in any shape it uses.
func cloudTime(value string) int64 {
	value = strings.TrimSpace(value)
	if value == "" {
		return 0
	}
	for _, layout := range []string{time.RFC3339Nano, time.RFC3339, "2006-01-02T15:04:05.999999999", "2006-01-02 15:04:05"} {
		if t, err := time.Parse(layout, value); err == nil {
			return t.Unix()
		}
	}
	return 0
}

// MarkSnippet wraps the query words in one line of cloud text with the same
// `{{` `}}` marks local hits use, so the matched words stand out everywhere.
func MarkSnippet(text string, terms []string) string {
	if len(terms) == 0 {
		return text
	}
	escaped := make([]string, 0, len(terms))
	seen := map[string]struct{}{}
	for _, term := range terms {
		term = strings.TrimSpace(strings.ToLower(term))
		if term == "" || len([]rune(term)) < 2 {
			continue
		}
		if _, ok := seen[term]; ok {
			continue
		}
		seen[term] = struct{}{}
		escaped = append(escaped, regexp.QuoteMeta(term))
	}
	if len(escaped) == 0 {
		return text
	}
	// Longest words first, so a short word does not split a longer match.
	slices.SortFunc(escaped, func(a, b string) int {
		return len(b) - len(a)
	})
	pattern := regexp.MustCompile(`(?i)` + strings.Join(escaped, "|"))
	return pattern.ReplaceAllString(text, "{{$0}}")
}

// mergeResults puts local and cloud hits in one ranked list and removes the
// duplicates each source can leave behind: the same thread found locally and
// in the cloud (a cloud turn run from this machine writes to both), and the
// same row returned twice.
func mergeResults(results []Result, limit int) []Result {
	localSessions := make(map[string]struct{}, len(results))
	for _, r := range results {
		if r.Source != SourceCloud {
			localSessions[r.SessionID] = struct{}{}
		}
	}
	deduped := make([]Result, 0, len(results))
	seenRow := make(map[string]struct{}, len(results))
	for _, r := range results {
		if r.Source == SourceCloud {
			if _, ok := localSessions[r.SessionID]; ok {
				// The local row already carries this session with its title,
				// part label and line; keep it and drop the cloud copy.
				continue
			}
		}
		key := r.SessionID + "\x00" + sanitizeText(PlainSnippet(r.Snippet))
		if r.Part == PartTitle {
			key = r.SessionID + "\x00title\x00" + sanitizeText(r.SessionTitle)
		}
		if _, ok := seenRow[key]; ok {
			continue
		}
		seenRow[key] = struct{}{}
		deduped = append(deduped, r)
	}
	slices.SortStableFunc(deduped, compareResults)
	deduped = CollapseTitles(deduped)
	if limit > 0 && len(deduped) > limit {
		deduped = deduped[:limit]
	}
	return deduped
}

// escapeQuery is used by tests to build URLs with the same escaping the
// client uses.
func escapeQuery(value string) string { return url.QueryEscape(value) }
