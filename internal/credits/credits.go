// Package credits reads how many Deca credits the signed-in account has
// left.
//
// The account API bills in credits, where $1 is 1000 credits. The only
// route that returns the balance is POST /get_user_credits: it reads the
// same "Users".credits column the gateway deducts from, so the number is
// the ledger rather than an estimate. Every other money route is
// something else: /deca/v1/ui/usage reports the web chat's weekly spend
// against a fixed $5 allowance, and /deca/v1/profile carries no balance.
// Star therefore reads this one route and shows nothing when it cannot.
package credits

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"math"
	"net/http"
	"net/url"
	"os"
	"strconv"
	"strings"
	"time"

	"github.com/charmbracelet/crush/internal/cloud"
)

const (
	// PerDollar is the account API's scale: $1 is 1000 credits.
	PerDollar = 1000

	// LowBalance is the balance, in credits, at which Star says once that
	// the account is running low. The gateway admits a request only when
	// the balance covers its prompt plus a 128k-token output budget, which
	// costs roughly 128 credits on the cheapest tier; 1000 credits is $1
	// and leaves room for several runs, so the notice arrives before a run
	// is refused rather than after.
	LowBalance = 1000

	// fetchTimeout bounds one balance read. A read that cannot answer in
	// this time is unknown, never a guess.
	fetchTimeout = 10 * time.Second
)

// ErrNoCredential means Star has no credential to read the balance with:
// no DECA_API_KEY and no saved `star login` session.
var ErrNoCredential = errors.New("not signed in")

// HTTPClient is used for balance reads. Tests point it at a stub server.
var HTTPClient = &http.Client{Timeout: fetchTimeout}

// Credentials returns the credential Star reads the balance with: an
// explicit API key wins, then the session id `star login` saved (or
// DECA_SESSION_ID).
func Credentials() (apiKey, sessionID string) {
	return strings.TrimSpace(os.Getenv("DECA_API_KEY")), cloud.SessionID()
}

// Fetch returns the credit balance for the signed-in account. apiKey is a
// personal API key; sessionID is the web session from `star login`. The
// route prefers a session id in the body over a Bearer token, so exactly
// one credential is sent: the key when there is one, otherwise the
// session id.
func Fetch(ctx context.Context, baseURL, apiKey, sessionID string) (float64, error) {
	baseURL = strings.TrimRight(strings.TrimSpace(baseURL), "/")
	if baseURL == "" {
		baseURL = cloud.DefaultAPIBaseURL
	}
	apiKey = strings.TrimSpace(apiKey)
	sessionID = strings.TrimSpace(sessionID)
	if apiKey == "" && sessionID == "" {
		return 0, ErrNoCredential
	}

	// The route parses JSON before it checks the credential, so the request
	// always carries a JSON body: the session id when there is one, an empty
	// object when the key is the credential.
	request := map[string]string{}
	if apiKey == "" {
		request["session_id"] = sessionID
	}
	payload, err := json.Marshal(request)
	if err != nil {
		return 0, fmt.Errorf("Failed to encode the balance request: %w", err)
	}

	req, err := http.NewRequestWithContext(ctx, http.MethodPost, baseURL+"/get_user_credits", bytes.NewReader(payload))
	if err != nil {
		return 0, fmt.Errorf("Failed to build the balance request: %w", err)
	}
	req.Header.Set("Content-Type", "application/json")
	if apiKey != "" {
		req.Header.Set("Authorization", "Bearer "+apiKey)
	}
	req.Header.Set("Accept", "application/json")
	req.Header.Set("User-Agent", "star-credits")

	resp, err := HTTPClient.Do(req)
	if err != nil {
		return 0, fmt.Errorf("Failed to reach the account server: %w", err)
	}
	defer resp.Body.Close() //nolint:errcheck

	switch resp.StatusCode {
	case http.StatusOK:
	case http.StatusUnauthorized, http.StatusForbidden:
		return 0, ErrNoCredential
	default:
		return 0, fmt.Errorf("The account server answered HTTP %d", resp.StatusCode)
	}

	raw, err := io.ReadAll(io.LimitReader(resp.Body, 64<<10))
	if err != nil {
		return 0, fmt.Errorf("Failed to read the balance response: %w", err)
	}
	var out struct {
		Credits *float64 `json:"credits"`
	}
	if err := json.Unmarshal(raw, &out); err != nil {
		return 0, fmt.Errorf("The account server sent no balance: %w", err)
	}
	if out.Credits == nil {
		return 0, errors.New("The account server sent no balance")
	}
	left := *out.Credits
	if math.IsNaN(left) || math.IsInf(left, 0) || left < 0 {
		return 0, fmt.Errorf("The account server sent an impossible balance (%v)", left)
	}
	return left, nil
}

// Read resolves the credentials and fetches the balance in one call, with
// the package's timeout.
func Read(ctx context.Context, baseURL string) (float64, error) {
	apiKey, sessionID := Credentials()
	return Fetch(ctx, baseURL, apiKey, sessionID)
}

// Reason reduces a fetch error to one short line for the terminal. It
// never names a credential.
func Reason(err error) string {
	switch {
	case err == nil:
		return ""
	case errors.Is(err, ErrNoCredential):
		return "not signed in"
	case errors.Is(err, context.DeadlineExceeded), errors.Is(err, context.Canceled):
		return "server did not answer"
	}
	var urlErr *url.Error
	if errors.As(err, &urlErr) {
		return "server did not answer"
	}
	if strings.Contains(err.Error(), "answered HTTP") {
		return "server did not answer"
	}
	return "server sent no balance"
}

// Format renders a balance exactly as the account states it: no rounding
// to whole credits and no digit beyond the ledger's own precision is
// dropped. Thousands are grouped for reading.
func Format(left float64) string {
	// The ledger states credits to two decimals. A value that is exactly
	// that precise prints with them trimmed; anything with more precision
	// prints in full rather than being rounded to fit.
	cents := math.Round(left * 100)
	text := strconv.FormatFloat(left, 'f', -1, 64)
	if math.Abs(left*100-cents) < 1e-6 {
		text = strconv.FormatFloat(cents/100, 'f', -1, 64)
	}
	return groupThousands(text)
}

func groupThousands(text string) string {
	whole, frac, hasFrac := strings.Cut(text, ".")
	sign := ""
	if strings.HasPrefix(whole, "-") {
		sign, whole = "-", strings.TrimPrefix(whole, "-")
	}
	if len(whole) <= 3 {
		if hasFrac {
			return sign + whole + "." + frac
		}
		return sign + whole
	}
	var b strings.Builder
	lead := len(whole) % 3
	if lead == 0 {
		lead = 3
	}
	b.WriteString(sign)
	b.WriteString(whole[:lead])
	for i := lead; i < len(whole); i += 3 {
		b.WriteByte(',')
		b.WriteString(whole[i : i+3])
	}
	if hasFrac {
		b.WriteByte('.')
		b.WriteString(frac)
	}
	return b.String()
}

// Tracker holds what the terminal shows about the account's money: the
// balance left, what the run in progress has spent, and what the last run
// cost. A run's cost is the ledger moving between two balance reads, not a
// price estimate, so a balance that rises mid-run (a top-up) leaves that
// run's cost unknown instead of reporting a negative or invented figure.
type Tracker struct {
	known  bool
	left   float64
	reason string

	running  bool
	runStart float64
	anchor   bool
	runSpent float64
	runExact bool

	lastRun      float64
	lastRunKnown bool

	lowNoticed bool
}

// Observe records a balance read. While a run is in progress the drop since
// its start is that run's spend so far.
func (t *Tracker) Observe(left float64) {
	t.known = true
	t.left = left
	t.reason = ""
	if left >= LowBalance {
		t.lowNoticed = false
	}
	if !t.running || !t.anchor {
		return
	}
	if left <= t.runStart {
		t.runSpent = t.runStart - left
		return
	}
	// The balance went up: a top-up landed, so this drop cannot be
	// attributed to the run. Say the run's cost is unknown.
	t.runExact = false
}

// Fail records that the balance could not be read. The previous figure is
// discarded: an out-of-date balance is still a wrong one.
func (t *Tracker) Fail(reason string) {
	t.known = false
	t.reason = reason
}

// StartRun marks the start of a run and anchors it to the current balance.
func (t *Tracker) StartRun() {
	t.running = true
	t.runStart = t.left
	t.anchor = t.known
	t.runSpent = 0
	t.runExact = t.known
}

// Running reports whether a run is in progress.
func (t *Tracker) Running() bool { return t.running }

// EndRun closes the run in progress and reports whether the ledger measured
// a cost for it. A run whose closing read still shows the starting balance
// is not reported as free: the gateway charges after the reply lands, so the
// caller asks again shortly and only then states the cost.
func (t *Tracker) EndRun() bool {
	measured := t.running && t.runExact && t.runSpent > 0
	if measured {
		t.lastRun = t.runSpent
		t.lastRunKnown = true
	}
	t.running = false
	return measured
}

// Anchor returns the balance the last run started from, and whether a
// figure measured from it is usable.
func (t *Tracker) Anchor() (float64, bool) { return t.runStart, t.runExact }

// SetLastRun records a measured cost for the last finished run. A zero drop
// means the ledger has not moved, which is unknown rather than free.
func (t *Tracker) SetLastRun(cost float64) {
	t.lastRun = cost
	t.lastRunKnown = cost > 0
}

// Left returns the balance and whether it is known.
func (t *Tracker) Left() (float64, bool) { return t.left, t.known }

// Reason returns why the balance is unknown.
func (t *Tracker) Reason() string { return t.reason }

// Spent returns what the run in progress has spent so far, when the ledger
// has measured it. A run the ledger has not charged yet reports nothing
// rather than zero, because zero would claim the run is free.
func (t *Tracker) Spent() (float64, bool) {
	if !t.running || !t.runExact || t.runSpent <= 0 {
		return 0, false
	}
	return t.runSpent, true
}

// LastRun returns what the last finished run cost, when the ledger measured
// it.
func (t *Tracker) LastRun() (float64, bool) {
	if t.running || !t.lastRunKnown {
		return 0, false
	}
	return t.lastRun, true
}

// TakeLowNotice reports whether the balance just crossed below LowBalance,
// and remembers that so it is said once. It becomes armed again only when
// the balance rises back above the threshold.
func (t *Tracker) TakeLowNotice() bool {
	if !t.known || t.left >= LowBalance || t.lowNoticed {
		return false
	}
	t.lowNoticed = true
	return true
}

// State is one line naming everything the tracker holds, for a render
// cache key.
func (t *Tracker) State() string {
	left, known := t.Left()
	spent, hasSpent := t.Spent()
	last, hasLast := t.LastRun()
	return fmt.Sprintf("%v|%v|%s|%v|%v|%v|%v|%v", known, left, t.reason, t.running, hasSpent, spent, hasLast, last)
}
