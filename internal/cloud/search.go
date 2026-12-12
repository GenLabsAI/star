package cloud

import (
	"context"
	"errors"
	"os"
	"strings"
)

// SessionSearchRoute is the account API call cloud session search needs: a
// text query in, the account's matching cloud sessions out. It does not exist
// today. The routes that do exist create, watch and delete one relay session;
// none of them lists or searches an account's sessions.
const SessionSearchRoute = "GET /deca/v1/cloud/sessions?q=<text>"

// ErrNoSessionSearch reports that cloud sessions cannot be searched. It is a
// fact about the API, not a failure of one request.
var ErrNoSessionSearch = errors.New("the account API has no cloud session search call")

// SessionHit is one cloud session search hit, as the API would return it.
// Nothing fills it yet; it names the shape [Client.SearchSessions] will decode
// once [SessionSearchRoute] exists.
type SessionHit struct {
	SessionID string `json:"session_id"`
	Title     string `json:"title"`
	Excerpt   string `json:"excerpt"`
	UpdatedAt int64  `json:"updated_at"`
}

// SearchSessions is the cloud half of session search.
//
// It reports [ErrNoSessionSearch] instead of an empty list, so a caller shows
// why cloud sessions are absent instead of "nothing matched". No request is
// sent: a made-up route would only produce a 404 that reads like an outage.
//
// Cloud turns run from this machine write into the local database, so those
// sessions are already in the local half of every search.
func (c *Client) SearchSessions(ctx context.Context, query string, limit int) ([]SessionHit, error) {
	if strings.TrimSpace(query) == "" {
		return nil, nil
	}
	return nil, ErrNoSessionSearch
}

// SessionSearchLine says in one line why cloud sessions are missing from a
// search: no account API, no sign-in, or no search route. Callers print it
// below their results so an empty cloud side never looks like no match.
func SessionSearchLine() string {
	if APIBaseURL() == "" {
		return "Cloud sessions: not searched — no account API is configured (set DECA_AGENT_API_BASE_URL)."
	}
	if strings.TrimSpace(envOrSession()) == "" {
		return "Cloud sessions: not searched — this machine is not signed in (run `star login`)."
	}
	return "Cloud sessions: not searched — the account API has no cloud session search call."
}

// envOrSession returns the credential a cloud search would send, or an empty
// string when this machine has none.
func envOrSession() string {
	if key := strings.TrimSpace(os.Getenv("DECA_API_KEY")); key != "" {
		return key
	}
	return sessionID()
}
