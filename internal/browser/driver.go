// Package browser drives a real browser from an agent tool.
//
// It is a bridge, not a second browser stack. The orb image already ships
// agent-browser (a CLI that keeps one Chrome alive between commands and
// returns the page as text with element refs), so Star does not embed a CDP
// client or bundle Playwright: it runs the installed CLI and speaks its
// language. That keeps one browser implementation on the machine, and it
// means the same code drives a local turn and a turn whose agent is running
// inside the cloud orb, because in both cases the command exists where the
// agent runs.
//
// The shape follows what the agent needs to verify a flow rather than a
// protocol: navigate, read the page as refs, act on a ref, wait, and capture
// a screenshot. Refs come from a snapshot and go stale when the page
// changes, so every action reports enough state (URL, snapshot) for the next
// step to be planned from what is actually on screen.
package browser

import (
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"time"
)

// DefaultBin is the command the bridge runs. It is installed in the orb
// image, and `npm install -g agent-browser` puts it on a workstation.
const DefaultBin = "agent-browser"

// DefaultSession is the browser session name used when the caller has no
// Star session id to scope it to.
const DefaultSession = "star"

const (
	// defaultTimeout bounds one CLI call. Navigation and snapshot can take
	// a few seconds on a cold browser; a hung call must not hold the turn.
	defaultTimeout = 45 * time.Second
	// maxOutput caps what one action returns to the model. A snapshot of a
	// dense page is large, and the model only needs enough to pick a ref.
	maxOutput = 16 << 10
)

// Actions the bridge understands. They map one-to-one onto agent-browser
// subcommands, so the tool stays a thin, predictable surface.
const (
	ActionNavigate   = "navigate"
	ActionBack       = "back"
	ActionForward    = "forward"
	ActionReload     = "reload"
	ActionSnapshot   = "snapshot"
	ActionClick      = "click"
	ActionType       = "type"
	ActionFill       = "fill"
	ActionPress      = "press"
	ActionSelect     = "select"
	ActionScroll     = "scroll"
	ActionUpload     = "upload"
	ActionWait       = "wait"
	ActionScreenshot = "screenshot"
	ActionGet        = "get"
	ActionClose      = "close"
)

// Actions lists the accepted action names, in documentation order.
var Actions = []string{
	ActionNavigate, ActionSnapshot, ActionClick, ActionType, ActionFill,
	ActionPress, ActionSelect, ActionScroll, ActionUpload, ActionWait,
	ActionScreenshot, ActionGet, ActionBack, ActionForward, ActionReload,
	ActionClose,
}

// Request is one browser step. Which fields matter depends on Action; Do
// rejects a request that is missing what its action needs instead of running
// a command that would fail obscurely.
type Request struct {
	Action string
	// URL is the page to open. A preview URL from the hosting side is
	// passed through unchanged; the bridge does not rewrite it.
	URL string
	// Ref is an element reference from a snapshot (@e3) or any selector
	// the CLI accepts (CSS, text, XPath).
	Ref string
	// Text is what to type or fill.
	Text string
	// Key is the key to press (Enter, Tab, Control+a).
	Key string
	// Value is the option for a select, by value or visible label.
	Value string
	// Direction and Pixels control scroll (down, 600).
	Direction string
	Pixels    int
	// Files are local paths for an upload, resolved against WorkingDir.
	Files []string
	// FullPage captures the whole document instead of the viewport.
	FullPage bool
	// TimeoutMS bounds a wait action; zero means the CLI default.
	TimeoutMS int
	// Get is the page fact to read: url, title, text, or value.
	Get string
	// WorkingDir resolves relative upload paths.
	WorkingDir string
}

// Result is what one step produced.
type Result struct {
	Action string
	// Output is the CLI's text: the snapshot tree, a page fact, or the
	// command's own confirmation.
	Output string
	// Screenshot is the local PNG path when the step captured one.
	Screenshot string
	// URL is the page URL after the step, when it could be read.
	URL string
}

// Driver runs one CLI session. Sessions are isolated by name so two Star
// sessions cannot type into each other's browser.
type Driver struct {
	bin      string
	session  string
	shotsDir string
	timeout  time.Duration
}

// Options configures a Driver.
type Options struct {
	// Bin overrides the command; empty means agent-browser from PATH.
	Bin string
	// Session scopes the browser instance; empty means DefaultSession.
	Session string
	// ShotsDir receives screenshots; empty means the system temp dir.
	ShotsDir string
	// Timeout bounds one call; zero means defaultTimeout.
	Timeout time.Duration
}

// New builds a driver from options, filling in defaults.
func New(opts Options) *Driver {
	d := &Driver{
		bin:      opts.Bin,
		session:  SanitizeSession(opts.Session),
		shotsDir: opts.ShotsDir,
		timeout:  opts.Timeout,
	}
	if d.bin == "" {
		d.bin = DefaultBin
	}
	if d.shotsDir == "" {
		d.shotsDir = os.TempDir()
	}
	if d.timeout <= 0 {
		d.timeout = defaultTimeout
	}
	return d
}

// Locate reports whether the bridge command is installed, and where.
func Locate() (string, error) {
	path, err := exec.LookPath(DefaultBin)
	if err != nil {
		return "", fmt.Errorf("%s is not installed: in an orb it ships with the image, and elsewhere `npm install -g agent-browser && agent-browser install` provides it", DefaultBin)
	}
	return path, nil
}

// SanitizeSession reduces a Star session id to the characters the CLI
// accepts in a session name. An empty or unusable id becomes DefaultSession.
func SanitizeSession(name string) string {
	var sb strings.Builder
	for _, r := range name {
		switch {
		case r >= 'a' && r <= 'z', r >= 'A' && r <= 'Z', r >= '0' && r <= '9', r == '-', r == '_':
			sb.WriteRune(r)
		default:
			sb.WriteByte('-')
		}
	}
	cleaned := strings.Trim(sb.String(), "-")
	if cleaned == "" {
		return DefaultSession
	}
	if len(cleaned) > 48 {
		cleaned = cleaned[:48]
	}
	return cleaned
}

// Do performs one step and returns what the model should see.
func (d *Driver) Do(ctx context.Context, req Request) (Result, error) {
	args, err := d.argv(req)
	if err != nil {
		return Result{Action: req.Action}, err
	}

	// A screenshot is the one action whose product is a file: name it
	// before the call so the result can report it even when the command's
	// own stdout is uninformative.
	shotPath := ""
	if req.Action == ActionScreenshot {
		shotPath = d.nextShotPath()
		if err := os.MkdirAll(filepath.Dir(shotPath), 0o755); err != nil {
			return Result{Action: req.Action}, fmt.Errorf("failed to create screenshot directory: %w", err)
		}
		args = append(args, shotPath)
	}

	output, err := d.run(ctx, args...)
	res := Result{Action: req.Action, Output: truncate(output)}
	if err != nil {
		return res, err
	}
	if shotPath != "" {
		if _, statErr := os.Stat(shotPath); statErr != nil {
			return res, fmt.Errorf("the screenshot command succeeded but wrote no file at %s", shotPath)
		}
		res.Screenshot = shotPath
	}

	// Report the page URL after navigation so the agent can tell a login
	// redirect from a form that silently stayed put. It is best effort: a
	// missing URL must not fail an action that worked.
	if req.Action == ActionNavigate || req.Action == ActionBack || req.Action == ActionForward || req.Action == ActionReload {
		if u, urlErr := d.run(ctx, d.global("get", "url")...); urlErr == nil {
			res.URL = strings.TrimSpace(u)
		}
	}
	return res, nil
}

// argv builds the CLI arguments for a request without touching the disk.
func (d *Driver) argv(req Request) ([]string, error) {
	switch req.Action {
	case ActionNavigate:
		if req.URL == "" {
			return nil, errors.New("navigate needs a url")
		}
		return d.global("open", req.URL), nil
	case ActionBack:
		return d.global("back"), nil
	case ActionForward:
		return d.global("forward"), nil
	case ActionReload:
		return d.global("reload"), nil
	case ActionSnapshot:
		// Interactive elements only: refs are for acting on, and the full
		// tree buries them in static text.
		return d.global("snapshot", "-i"), nil
	case ActionClick:
		if req.Ref == "" {
			return nil, errors.New("click needs a ref")
		}
		return d.global("click", req.Ref), nil
	case ActionType:
		if req.Ref == "" || req.Text == "" {
			return nil, errors.New("type needs a ref and text")
		}
		return d.global("type", req.Ref, "--", req.Text), nil
	case ActionFill:
		if req.Ref == "" {
			return nil, errors.New("fill needs a ref")
		}
		return d.global("fill", req.Ref, "--", req.Text), nil
	case ActionPress:
		if req.Key == "" {
			return nil, errors.New("press needs a key")
		}
		return d.global("press", "--", req.Key), nil
	case ActionSelect:
		if req.Ref == "" || req.Value == "" {
			return nil, errors.New("select needs a ref and value")
		}
		return d.global("select", req.Ref, "--", req.Value), nil
	case ActionScroll:
		dir := req.Direction
		if dir == "" {
			dir = "down"
		}
		args := d.global("scroll", dir)
		if req.Pixels > 0 {
			args = append(args, fmt.Sprint(req.Pixels))
		}
		return args, nil
	case ActionUpload:
		if req.Ref == "" || len(req.Files) == 0 {
			return nil, errors.New("upload needs a ref and files")
		}
		args := d.global("upload", req.Ref)
		for _, f := range req.Files {
			args = append(args, resolvePath(req.WorkingDir, f))
		}
		return args, nil
	case ActionWait:
		args := d.global("wait")
		if req.TimeoutMS > 0 {
			args = append(args, "--timeout", fmt.Sprint(req.TimeoutMS))
		}
		switch {
		case req.Text != "":
			args = append(args, "--text", req.Text)
		case req.Ref != "":
			args = append(args, req.Ref)
		default:
			return nil, errors.New("wait needs text or a ref")
		}
		return args, nil
	case ActionScreenshot:
		args := d.global("screenshot")
		if req.FullPage {
			args = append(args, "--full")
		}
		return args, nil
	case ActionGet:
		what := req.Get
		if what == "" {
			what = "url"
		}
		switch what {
		case "url", "title":
			return d.global("get", what), nil
		case "text", "value":
			if req.Ref == "" {
				return nil, fmt.Errorf("get %s needs a ref", what)
			}
			return d.global("get", what, req.Ref), nil
		default:
			return nil, fmt.Errorf("get accepts url, title, text or value, not %q", what)
		}
	case ActionClose:
		return d.global("close"), nil
	default:
		return nil, fmt.Errorf("unknown action %q; use one of: %s", req.Action, strings.Join(Actions, ", "))
	}
}

// global prefixes a subcommand with the session flag, so every call in a
// Star session lands in the same browser instance.
func (d *Driver) global(args ...string) []string {
	return append([]string{"--session", d.session}, args...)
}

// run executes one CLI call and folds stderr into the error, so the model
// sees why a click failed (hidden, covered, stale ref) rather than "exit 1".
func (d *Driver) run(ctx context.Context, args ...string) (string, error) {
	ctx, cancel := context.WithTimeout(ctx, d.timeout)
	defer cancel()

	cmd := exec.CommandContext(ctx, d.bin, args...)
	var stdout, stderr strings.Builder
	cmd.Stdout = &stdout
	cmd.Stderr = &stderr
	err := cmd.Run()
	out := strings.TrimSpace(stdout.String())
	errText := strings.TrimSpace(stderr.String())

	if err != nil {
		if errors.Is(ctx.Err(), context.DeadlineExceeded) {
			return out, fmt.Errorf("%s timed out after %s", args[0], d.timeout)
		}
		if errText != "" {
			return out, fmt.Errorf("%s", errText)
		}
		return out, fmt.Errorf("%s failed: %w", strings.Join(args, " "), err)
	}
	if out == "" && errText != "" {
		out = errText
	}
	return out, nil
}

// nextShotPath picks a unique file name, so two captures in one session
// never overwrite each other and the transcript link stays valid.
func (d *Driver) nextShotPath() string {
	stamp := time.Now().Format("20060102-150405.000")
	return filepath.Join(d.shotsDir, "shot-"+strings.ReplaceAll(stamp, ".", "-")+".png")
}

// resolvePath anchors a relative upload path at the agent's working
// directory, which may differ from the bridge's process directory.
func resolvePath(workingDir, p string) string {
	if p == "" || filepath.IsAbs(p) || workingDir == "" {
		return p
	}
	return filepath.Join(workingDir, p)
}

// truncate keeps one action's output usable as context.
func truncate(s string) string {
	if len(s) <= maxOutput {
		return s
	}
	return s[:maxOutput] + fmt.Sprintf("\n\n[output truncated to %d bytes]", maxOutput)
}
