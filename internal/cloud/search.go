package cloud

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"os"
	"strconv"
	"strings"
	"time"
)

// SessionSearchRoute is the account API call for cloud session search: a text
// query in, the account's matching cloud sessions out. It takes q, limit,
// cursor, since and project, and needs the user's session cookie (or API key).
const SessionSearchRoute = "GET /deca/v1/cloud/sessions?q=<text>"

// SessionHit is one cloud session search hit, as the account API returns it.
type SessionHit struct {
	ThreadID   string  `json:"thread_id"`
	SessionID  string  `json:"session_id,omitempty"`
	Title      string  `json:"title"`
	ProjectKey string  `json:"project_key"`
	Excerpt    string  `json:"excerpt"`
	Timestamp  string  `json:"timestamp"`
	Sequence   int     `json:"sequence"`
	Kind       string  `json:"kind"`
	Score      float64 `json:"score"`
	Cursor     string  `json:"cursor"`
}

// SessionSearchResult is one page of cloud session search hits.
type SessionSearchResult struct {
	Hits       []SessionHit `json:"hits"`
	HasMore    bool         `json:"has_more"`
	NextCursor string       `json:"next_cursor"`
	Limit      int          `json:"limit"`
	Query      string       `json:"query"`
}

// SessionSearchOptions narrows one cloud session search.
type SessionSearchOptions struct {
	Query   string
	Limit   int
	Cursor  string
	Since   time.Time
	Project string
}

// SearchSessions asks the account API for the cloud sessions that match a
// query. It sends the same credentials every other cloud call uses: the
// sessionid cookie from `star login` (or DECA_SESSION_ID) and, when set, the
// DECA_API_KEY bearer token.
func (c *Client) SearchSessions(ctx context.Context, opts SessionSearchOptions) (SessionSearchResult, error) {
	query := strings.TrimSpace(opts.Query)
	if query == "" {
		return SessionSearchResult{Hits: []SessionHit{}}, nil
	}
	params := url.Values{}
	params.Set("q", query)
	if opts.Limit > 0 {
		// The route accepts a page size from 1 to 100.
		params.Set("limit", strconv.Itoa(min(max(opts.Limit, 1), 100)))
	}
	if opts.Cursor != "" {
		params.Set("cursor", opts.Cursor)
	}
	if !opts.Since.IsZero() {
		params.Set("since", opts.Since.UTC().Format(time.RFC3339))
	}
	if strings.TrimSpace(opts.Project) != "" {
		params.Set("project", strings.TrimSpace(opts.Project))
	}

	body, status, err := c.doOnce(ctx, http.MethodGet, "/deca/v1/cloud/sessions?"+params.Encode(), nil)
	if err != nil {
		return SessionSearchResult{}, err
	}
	switch {
	case status == http.StatusUnauthorized || status == http.StatusForbidden:
		return SessionSearchResult{}, errors.New("Cloud session search was refused; sign in again with `star login`")
	case status == http.StatusNotFound:
		return SessionSearchResult{}, errors.New("The account API does not have the cloud session search route")
	case status != http.StatusOK:
		return SessionSearchResult{}, fmt.Errorf("Cloud session search failed: HTTP %d: %s", status, truncate(string(body), 200))
	}
	var out SessionSearchResult
	if err := json.Unmarshal(body, &out); err != nil {
		return SessionSearchResult{}, fmt.Errorf("Failed to decode cloud session search results: %w", err)
	}
	if out.Hits == nil {
		out.Hits = []SessionHit{}
	}
	return out, nil
}

// SessionSearchLine says in one line why cloud sessions are missing from a
// search. An empty string means the machine has a credential and cloud
// sessions are searched.
func SessionSearchLine() string {
	if !SearchSignedIn() {
		return "Cloud sessions: not searched — this machine is not signed in (run `star login` or set DECA_API_KEY)."
	}
	return ""
}

// SearchSignedIn reports whether this machine has a credential the cloud
// session search route accepts: the user's session cookie from `star login`
// (or DECA_SESSION_ID), or the user's DECA_API_KEY bearer token.
func SearchSignedIn() bool {
	if strings.TrimSpace(sessionID()) != "" {
		return true
	}
	return strings.TrimSpace(os.Getenv("DECA_API_KEY")) != ""
}
