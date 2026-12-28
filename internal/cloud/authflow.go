package cloud

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"fmt"
	"net"
	"net/http"
	"net/url"
	"os"
	"strings"
	"time"

	"github.com/charmbracelet/crush/internal/oauth/callback"
)

const (
	// defaultAuthURL is the Deca website page that trades the browser's
	// GenLabs session for a session id the CLI can save. It lives on the
	// site users are already signed in to, not on the API host.
	defaultAuthURL = "https://deca.genlabs.dev/deca/v1/auth/cli"
	// authPath is the path the auth page is served on, kept for callers that
	// build their own URL from a website origin.
	authPath = "/deca/v1/auth/cli"
	// loginCallbackPath is the loopback path the auth page redirects to.
	loginCallbackPath = "/callback"
	// loginTimeout bounds how long `star login` waits for the browser.
	loginTimeout = 10 * time.Minute
)

// loginResult is what the loopback callback hands back to Wait.
type loginResult struct {
	sessionID string
	err       error
}

// LoginFlow runs the GenLabs browser sign-in: it serves a loopback redirect
// target, sends the user to the genlabsapi auth page, and receives the
// session id that page hands back once the browser has one.
type LoginFlow struct {
	authorizeURL string
	redirectURI  string
	state        string
	listener     net.Listener
	server       *http.Server
	result       chan loginResult
}

// StartLogin opens the loopback callback listener and returns the flow
// holding the auth URL to open in a browser.
func StartLogin() (*LoginFlow, error) {
	state, err := loginState()
	if err != nil {
		return nil, err
	}
	listener, err := (&net.ListenConfig{}).Listen(context.Background(), "tcp", "127.0.0.1:0")
	if err != nil {
		return nil, fmt.Errorf("Failed to open the sign-in callback port: %w", err)
	}
	port := listener.Addr().(*net.TCPAddr).Port

	flow := &LoginFlow{
		redirectURI: fmt.Sprintf("http://127.0.0.1:%d%s", port, loginCallbackPath),
		state:       state,
		listener:    listener,
		result:      make(chan loginResult, 1),
	}
	flow.authorizeURL = authURL(flow.redirectURI, state)

	mux := http.NewServeMux()
	mux.HandleFunc(loginCallbackPath, flow.handleCallback)
	flow.server = &http.Server{Handler: mux, ReadHeaderTimeout: 10 * time.Second}

	go func() {
		// Serve until Close. A listener closed mid-flow reports
		// ErrServerClosed, which is expected.
		_ = flow.server.Serve(listener)
	}()

	return flow, nil
}

// URL returns the page to open in a browser.
func (f *LoginFlow) URL() string {
	return f.authorizeURL
}

// RedirectURI is the loopback URI registered with the auth page. Exposed for
// tests and diagnostics.
func (f *LoginFlow) RedirectURI() string {
	return f.redirectURI
}

// Wait blocks until the browser comes back with a session id, the page
// reports an error, or the sign-in times out.
func (f *LoginFlow) Wait(ctx context.Context) (string, error) {
	ctx, cancel := context.WithTimeout(ctx, loginTimeout)
	defer cancel()

	select {
	case res := <-f.result:
		if res.err != nil {
			return "", res.err
		}
		return res.sessionID, nil
	case <-ctx.Done():
		if errors.Is(ctx.Err(), context.DeadlineExceeded) {
			return "", errors.New("GenLabs sign-in timed out; run `star login` again")
		}
		return "", ctx.Err()
	}
}

// Close shuts down the callback listener. It is safe to call more than once
// and on a flow that never started.
func (f *LoginFlow) Close() {
	if f.server != nil {
		_ = f.server.Close()
	}
}

// handleCallback renders the landing page and hands the redirect to Wait.
func (f *LoginFlow) handleCallback(w http.ResponseWriter, r *http.Request) {
	query := r.URL.Query()
	res := loginResult{}

	switch {
	case query.Get("error") != "":
		msg := fmt.Sprintf("GenLabs sign-in failed (%s)", query.Get("error"))
		if desc := strings.TrimSpace(query.Get("error_description")); desc != "" {
			msg += ": " + strings.TrimSuffix(desc, ".")
		}
		res.err = errors.New(msg + ". Run `star login` again")
	case query.Get("state") != f.state:
		res.err = errors.New("GenLabs sign-in returned the wrong state: this link is no longer valid. Run `star login` again")
	case strings.TrimSpace(query.Get("session_id")) == "":
		res.err = errors.New("GenLabs sign-in returned no session id. Run `star login` again")
	default:
		res.sessionID = strings.TrimSpace(query.Get("session_id"))
	}

	page := callback.Result{Subject: "GenLabs"}
	if res.err != nil {
		// The page gets the plain sentence Star also shows in the terminal,
		// not an internal error code. The terminal error printer adds the
		// final period, so the page adds its own.
		page.ErrorCode = "Sign-in failed"
		page.ErrorDescription = res.err.Error()
		if !strings.HasSuffix(page.ErrorDescription, ".") {
			page.ErrorDescription += "."
		}
	}
	_ = callback.Serve(w, page)

	select {
	case f.result <- res:
	default:
		// A reload of the landing page must not queue a second result.
	}
}

// authURL builds the Deca website sign-in URL. DECA_AUTH_URL overrides the
// page itself, so a staging site can serve its own copy.
func authURL(redirectURI, state string) string {
	base := strings.TrimRight(strings.TrimSpace(os.Getenv("DECA_AUTH_URL")), "/")
	if base == "" {
		base = defaultAuthURL
	}
	u, err := url.Parse(base)
	if err != nil {
		// base came from our own defaults or an env var; if it cannot be
		// parsed, append the query by hand so the flow still starts and the
		// browser reports the bad URL.
		sep := "?"
		if strings.Contains(base, "?") {
			sep = "&"
		}
		return base + sep + "redirect_uri=" + url.QueryEscape(redirectURI) + "&state=" + url.QueryEscape(state)
	}
	q := u.Query()
	q.Set("redirect_uri", redirectURI)
	q.Set("state", state)
	u.RawQuery = q.Encode()
	return u.String()
}

// loginState returns the random nonce the callback checks, so another page
// cannot hand Star a session id it did not ask for.
func loginState() (string, error) {
	var buf [16]byte
	if _, err := rand.Read(buf[:]); err != nil {
		return "", fmt.Errorf("Failed to generate the sign-in state: %w", err)
	}
	return hex.EncodeToString(buf[:]), nil
}
