package agent

import (
	"bytes"
	"errors"
	"io"
	"io/fs"
	"net/http"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"testing"
)

// fixturePathReplayer makes cassette replay independent of where the fixture
// lives.
//
// The cassettes under testdata were recorded against one fixed fixture root,
// and that root is baked into both sides of every interaction: the system
// prompt carries "Working directory: <root>", and the recorded model calls and
// echoed tool results carry "<root>/go.mod" and friends. testEnv now gives
// each test its own t.TempDir(), so the root can never equal the recorded one
// and every interaction would miss the matcher.
//
// This replayer rewrites exactly one string in the traffic that flows through
// the VCR recorder:
//
//   - outgoing request bodies have the test's fixture root replaced by the
//     root the cassette was recorded with, so the VCR matcher keeps comparing
//     bodies byte for byte;
//   - replayed response bodies (the recorded model output) have that recorded
//     root replaced by the test's real root, so the tool calls the model asks
//     for act on the files the test actually created, and the tool results
//     echoed back in the next request line up again.
//
// Nothing outside the fixture root is normalized: any other path in a request
// or in a recorded response is compared exactly as before, so a real path
// regression elsewhere still fails the replay.
//
// The recorded side cannot be rewritten in place: charm.land/x/vcr builds the
// recorder itself, so its matcher and the cassette it loads are private and
// nothing can rewrite an interaction before matching. Rewriting the request
// into the recorded spelling buys the same blindness to where the fixture
// lives without reimplementing the matcher or editing the cassettes.
type fixturePathReplayer struct {
	next      http.RoundTripper
	canonical rootRewrite
	restore   rootRewrite
}

// rootRewrite maps every spelling of one fixture root onto another root.
type rootRewrite struct {
	from []string
	to   string
}

// newFixturePathReplayer wraps rt so that a cassette recorded against a
// different fixture root replays against root. The recorded root is read out
// of the cassette itself rather than hardcoded, so re-recorded cassettes keep
// working, and a cassette that does not exist yet is passed through untouched
// because then real root and recorded root are the same directory anyway.
func newFixturePathReplayer(t *testing.T, rt http.RoundTripper, root string) http.RoundTripper {
	t.Helper()
	root = filepath.Clean(root)
	recorded := recordedFixtureRoot(t)
	if root == "" || recorded == "" || recorded == root {
		return rt
	}
	return &fixturePathReplayer{
		next:      rt,
		canonical: rootRewrite{from: rootSpellings(root), to: recorded},
		restore:   rootRewrite{from: rootSpellings(recorded), to: root},
	}
}

// recordedFixtureRoot returns the fixture root the cassette for the running
// test was recorded with, or "" when there is no cassette or it has no
// working directory line.
func recordedFixtureRoot(t *testing.T) string {
	t.Helper()
	// Keep in step with vcr.NewRecorder, which names the cassette after
	// t.Name().
	cassette := filepath.Join("testdata", t.Name()) + ".yaml"
	raw, err := os.ReadFile(cassette)
	if errors.Is(err, fs.ErrNotExist) {
		return ""
	}
	if err != nil {
		t.Fatalf("read cassette %s: %v", cassette, err)
	}
	match := recordedWorkingDirectory.FindSubmatch(raw)
	if match == nil {
		return ""
	}
	return filepath.Clean(filepath.FromSlash(string(match[1])))
}

// recordedWorkingDirectory matches the working directory line coder.md.tpl
// writes into the system prompt, which is the one place every recorded
// interaction states the fixture root.
var recordedWorkingDirectory = regexp.MustCompile(`Working directory: ([^\\\s"']+)`)

// rootSpellings returns the ways root can appear in recorded traffic: the
// native path, the slash form the prompt is built with, and, on macOS, both
// sides of the /var versus /private/var symlink, because a path can gain or
// lose that prefix depending on whether it was resolved. Longest spelling
// first, so a shorter one never rewrites part of a longer one.
func rootSpellings(root string) []string {
	root = filepath.Clean(root)
	spellings := make([]string, 0, 4)
	seen := make(map[string]struct{}, 4)
	add := func(spelling string) {
		if spelling == "" {
			return
		}
		if _, ok := seen[spelling]; ok {
			return
		}
		seen[spelling] = struct{}{}
		spellings = append(spellings, spelling)
	}
	add(root)
	add(filepath.ToSlash(root))
	switch {
	case strings.HasPrefix(root, "/private/"):
		add(strings.TrimPrefix(root, "/private"))
	case strings.HasPrefix(root, "/var/"), strings.HasPrefix(root, "/tmp/"):
		add("/private" + root)
	}
	sort.Slice(spellings, func(i, j int) bool {
		return len(spellings[i]) > len(spellings[j])
	})
	return spellings
}

// apply replaces every spelling of the source root in body with the target.
func (r rootRewrite) apply(body []byte) []byte {
	for _, from := range r.from {
		body = bytes.ReplaceAll(body, []byte(from), []byte(r.to))
	}
	return body
}

// RoundTrip rewrites the fixture root in the request body on the way in and
// in the replayed response body on the way out.
func (p *fixturePathReplayer) RoundTrip(req *http.Request) (*http.Response, error) {
	if req.Body != nil && req.Body != http.NoBody {
		body, err := io.ReadAll(req.Body)
		if err != nil {
			return nil, err
		}
		if err := req.Body.Close(); err != nil {
			return nil, err
		}
		body = p.canonical.apply(body)
		req.Body = io.NopCloser(bytes.NewReader(body))
		req.GetBody = func() (io.ReadCloser, error) {
			return io.NopCloser(bytes.NewReader(body)), nil
		}
		req.ContentLength = int64(len(body))
	}

	resp, err := p.next.RoundTrip(req)
	if err != nil {
		return nil, err
	}
	if resp.Body == nil || resp.Body == http.NoBody {
		return resp, nil
	}

	body, err := io.ReadAll(resp.Body)
	if err != nil {
		resp.Body.Close()
		return nil, err
	}
	if err := resp.Body.Close(); err != nil {
		return nil, err
	}
	resp.Body = io.NopCloser(bytes.NewReader(p.restore.apply(body)))
	return resp, nil
}
