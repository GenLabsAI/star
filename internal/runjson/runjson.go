// Package runjson gives `star run` a machine-readable answer, a stream
// of events, and documented exit codes. It also enforces the turn and
// spend caps. Plain text stays the default.
package runjson

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"math"
	"strings"
)

// Mode is the output format of a non-interactive run.
type Mode int

const (
	// Text writes the answer as plain text. This is the default.
	Text Mode = iota
	// Object writes the whole answer as one JSON object at the end.
	Object
	// Events writes one JSON event per line as the work happens.
	Events
)

// Exit codes of `star run`. Other failures exit 1.
const (
	ExitSuccess     = 0
	ExitFailure     = 1
	ExitRefused     = 2
	ExitToolFailure = 3
	ExitCapHit      = 4
)

// Exit reasons. They explain an exit code in the JSON output.
const (
	ReasonSuccess     = "success"
	ReasonError       = "error"
	ReasonRefused     = "refused"
	ReasonToolFailure = "tool_failure"
	ReasonCapHit      = "cap_hit"
)

// Kinds of caps a run can hit.
const (
	LimitTurns   = "turns"
	LimitCostUSD = "cost_usd"
)

// Event types of the JSON event stream.
const (
	EventStart = "start"
	EventText  = "text"
	EventTurn  = "turn"
	EventTool  = "tool"
	EventCap   = "cap"
	EventEnd   = "end"
)

// Options configures a Writer. The zero value writes plain text with no
// caps.
type Options struct {
	Mode Mode
	// MaxTurns stops the run after this many model turns. Zero means no
	// cap.
	MaxTurns int
	// MaxCostUSD stops the run when the session has spent this many US
	// dollars during the run. Zero means no cap.
	MaxCostUSD float64
}

// Limit reports which cap stopped a run, and the value of that cap.
type Limit struct {
	Kind  string  `json:"kind"`
	Value float64 `json:"value"`
}

// Result is the single JSON object of --json, and the payload of the
// end event.
type Result struct {
	OK         bool    `json:"ok"`
	Text       string  `json:"text"`
	SessionID  string  `json:"session_id"`
	ExitCode   int     `json:"exit_code"`
	ExitReason string  `json:"exit_reason"`
	Turns      int     `json:"turns"`
	CostUSD    float64 `json:"cost_usd"`
	Limit      *Limit  `json:"limit,omitempty"`
	Error      string  `json:"error,omitempty"`
}

// Event is one line of the --json-events stream.
type Event struct {
	Type      string  `json:"type"`
	SessionID string  `json:"session_id,omitempty"`
	Text      string  `json:"text,omitempty"`
	Turn      int     `json:"turn,omitempty"`
	Name      string  `json:"name,omitempty"`
	OK        *bool   `json:"ok,omitempty"`
	Refused   bool    `json:"refused,omitempty"`
	Limit     *Limit  `json:"limit,omitempty"`
	Result    *Result `json:"result,omitempty"`
}

// ExitError carries a documented exit code out of a run.
type ExitError struct {
	Code    int
	Reason  string
	Message string
}

// Error implements the error interface.
func (e *ExitError) Error() string { return e.Message }

// ExitCode returns the documented exit code of err, or 0 when err is
// not an *ExitError.
func ExitCode(err error) int {
	var e *ExitError
	if errors.As(err, &e) {
		return e.Code
	}
	return 0
}

// IsRefusal reports whether a failed tool result is Star refusing a
// tool call because permission was denied.
func IsRefusal(content string) bool {
	c := strings.ToLower(content)
	return strings.Contains(c, "user denied permission") ||
		strings.Contains(c, "permission denied by hook")
}

// Writer owns the output of one non-interactive run. It counts turns,
// tracks spend and notices refusals and tool failures.
type Writer struct {
	out  io.Writer
	enc  *json.Encoder
	opts Options

	text     strings.Builder
	turns    int
	turnIDs  map[string]struct{}
	toolIDs  map[string]struct{}
	costBase float64
	cost     float64
	wantMore bool

	refused    bool
	toolFailed bool
	limit      *Limit
	sessionID  string
}

// New returns a Writer. In text mode it writes to out as text arrives.
func New(out io.Writer, opts Options) *Writer {
	w := &Writer{
		out:     out,
		opts:    opts,
		turnIDs: make(map[string]struct{}),
		toolIDs: make(map[string]struct{}),
	}
	if out != nil {
		w.enc = json.NewEncoder(out)
		w.enc.SetEscapeHTML(false)
	}
	return w
}

// JSON reports whether the writer emits JSON.
func (w *Writer) JSON() bool { return w.opts.Mode != Text }

// Start records the session and, in event mode, writes the start event.
func (w *Writer) Start(sessionID string) {
	w.sessionID = sessionID
	w.emit(Event{Type: EventStart, SessionID: sessionID})
}

// Text adds answer text. In plain mode it writes the text at once; in
// event mode it writes one text event.
func (w *Writer) Text(s string) {
	if s == "" {
		return
	}
	w.text.WriteString(s)
	switch w.opts.Mode {
	case Text:
		if w.out != nil {
			_, _ = io.WriteString(w.out, s)
		}
	case Events:
		w.emit(Event{Type: EventText, Text: s})
	}
}

// Turn records one model turn. more is true when the turn ended with tool
// use, so another turn will follow. A message is counted once, on its
// first update; later updates of the same message still report whether
// the turn wants more, because that is only known when it finishes.
func (w *Writer) Turn(messageID string, more bool) {
	w.wantMore = more
	if messageID != "" {
		if _, ok := w.turnIDs[messageID]; ok {
			return
		}
		w.turnIDs[messageID] = struct{}{}
	}
	w.turns++
	w.emit(Event{Type: EventTurn, Turn: w.turns})
}

// SetTurns raises the turn count to n. Callers use it with the number of
// steps the agent reports when it finishes, which is exact even when no
// message event was observed.
func (w *Writer) SetTurns(n int) {
	if n > w.turns {
		w.turns = n
	}
}

// CountTurn counts a turn read from the session after the run. It never
// arms the turn cap: the run is over, so no further turn can start.
func (w *Writer) CountTurn(messageID string) {
	if messageID != "" {
		if _, ok := w.turnIDs[messageID]; ok {
			return
		}
		w.turnIDs[messageID] = struct{}{}
	}
	w.turns++
}

// ToolResult records one tool result. A tool result is counted once per
// message and call.
func (w *Writer) ToolResult(messageID, toolCallID, name string, failed, refused bool) {
	key := messageID + "/" + toolCallID
	if messageID != "" || toolCallID != "" {
		if _, ok := w.toolIDs[key]; ok {
			return
		}
		w.toolIDs[key] = struct{}{}
	}
	if failed {
		w.toolFailed = true
	}
	if refused {
		w.refused = true
	}
	ok := !failed
	w.emit(Event{Type: EventTool, Name: name, OK: &ok, Refused: refused})
}

// SetCostBaseline records the session spend before the run, so the cap
// applies to this run only.
func (w *Writer) SetCostBaseline(total float64) {
	w.costBase = total
}

// SetCostUSD records the current session spend.
func (w *Writer) SetCostUSD(total float64) {
	if total < w.costBase {
		return
	}
	w.cost = total - w.costBase
}

// CostUSD returns the spend of this run.
func (w *Writer) CostUSD() float64 { return w.cost }

// Limit reports the cap that stopped the run, or nil. It records the
// cap once, so the caller can check it after every event.
func (w *Writer) Limit() *Limit {
	if w.limit != nil {
		return w.limit
	}
	switch {
	case w.opts.MaxTurns > 0 && w.turns >= w.opts.MaxTurns && w.wantMore:
		w.limit = &Limit{Kind: LimitTurns, Value: float64(w.opts.MaxTurns)}
	case w.opts.MaxCostUSD > 0 && w.cost >= w.opts.MaxCostUSD:
		w.limit = &Limit{Kind: LimitCostUSD, Value: w.opts.MaxCostUSD}
	default:
		return nil
	}
	w.emit(Event{Type: EventCap, Limit: w.limit})
	return w.limit
}

// Finish writes the final answer and returns the run's exit error, if
// the run did not succeed. The returned Result is nil only when the
// output cannot be written.
func (w *Writer) Finish(runErr error) (*Result, error) {
	r := &Result{
		Text:       w.text.String(),
		SessionID:  w.sessionID,
		Turns:      w.turns,
		CostUSD:    round6(w.cost),
		ExitReason: ReasonSuccess,
	}
	switch {
	case w.limit != nil:
		r.ExitCode = ExitCapHit
		r.ExitReason = ReasonCapHit
		r.Limit = w.limit
		r.Error = limitMessage(w.limit)
	case runErr != nil:
		r.ExitCode = ExitFailure
		r.ExitReason = ReasonError
		r.Error = runErr.Error()
	case w.refused:
		r.ExitCode = ExitRefused
		r.ExitReason = ReasonRefused
		r.Error = "a tool call was refused: permission denied"
	case w.toolFailed && strings.TrimSpace(r.Text) == "":
		r.ExitCode = ExitToolFailure
		r.ExitReason = ReasonToolFailure
		r.Error = "a tool failed and the run ended without an answer"
	}
	r.OK = r.ExitCode == ExitSuccess

	switch w.opts.Mode {
	case Object:
		if err := w.encode(*r); err != nil {
			return nil, err
		}
	case Events:
		end := *r
		end.Text = ""
		w.emit(Event{Type: EventEnd, Result: &end})
	}
	if r.ExitCode != ExitSuccess {
		return r, &ExitError{Code: r.ExitCode, Reason: r.ExitReason, Message: r.Error}
	}
	return r, nil
}

func (w *Writer) emit(e Event) {
	if w.opts.Mode != Events {
		return
	}
	_ = w.encode(e)
}

func (w *Writer) encode(v any) error {
	if w.enc == nil {
		return nil
	}
	return w.enc.Encode(v)
}

func limitMessage(l *Limit) string {
	if l.Kind == LimitCostUSD {
		return fmt.Sprintf("cost cap reached ($%.4f)", l.Value)
	}
	return fmt.Sprintf("turn cap reached (%.0f turns)", l.Value)
}

func round6(v float64) float64 {
	return math.Round(v*1e6) / 1e6
}
