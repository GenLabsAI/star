package preview

import (
	"context"
	"net/http"
	"strings"
	"time"
)

// livenessTimeout bounds one check; a preview that does not answer in
// time is reported as ended rather than left looking open.
const livenessTimeout = 6 * time.Second

// Alive reports whether a preview URL still answers. The edge answers 200
// for a live preview and 404 or 5xx once the record is gone or its runner
// detached, so the status code is enough and the page is never fetched.
func Alive(ctx context.Context, rawURL string) bool {
	if err := ValidateURL(rawURL); err != nil {
		return false
	}
	ctx, cancel := context.WithTimeout(ctx, livenessTimeout)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, http.MethodHead, strings.TrimSpace(rawURL), nil)
	if err != nil {
		return false
	}
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		return false
	}
	defer resp.Body.Close()
	// A dev server that refuses HEAD but serves GET is still up; only a
	// missing preview (404/410) or a dead runner (5xx) is reported as ended.
	switch {
	case resp.StatusCode == http.StatusNotFound, resp.StatusCode == http.StatusGone:
		return false
	case resp.StatusCode == http.StatusMethodNotAllowed:
		return true
	case resp.StatusCode >= 500:
		return false
	default:
		return true
	}
}
