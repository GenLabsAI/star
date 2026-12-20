package memory

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"strings"
	"sync"
	"time"

	"charm.land/fantasy"
	"github.com/charmbracelet/crush/internal/knowledge"
	"github.com/charmbracelet/crush/internal/message"
)

// MinSteps is how much work a turn has to have done before extraction
// considers it. A question answered from reading is not a source of
// durable knowledge; a turn that ran commands and changed files is.
const MinSteps = 3

// MaxNotes bounds one extraction, so a chatty turn cannot flood the store.
// The benchmark raised this from two: a real turn can leave three distinct
// traps, and the cap was dropping the third while storing a narration note
// the model offered first. See artifacts/memory-eval/report.md.
const MaxNotes = 3

// MaxBody keeps an extracted note in the same size class as a written one.
const MaxBody = 4 << 10

// Gate is the set of thresholds that decide what extraction keeps. The
// zero value means the shipped default for each field, so a caller can
// change one threshold without repeating the others.
//
// These are measured numbers, not guesses: artifacts/memory-eval holds
// the labelled transcripts and the harness that scores this gate, and
// docs/memory.md records the before and after. Changing a default here
// means rerunning that harness and updating the report.
type Gate struct {
	// MinSteps is how much work a turn must have done to be considered.
	MinSteps int
	// MaxNotes bounds how many notes one turn may store.
	MaxNotes int
	// Similar is the containment score at which two notes count as the
	// same note.
	Similar float64
	// DisableContentFilter turns off the narration and credential
	// checks. The zero value keeps them on. It exists for the benchmark,
	// which reports the counterfactual before those filters existed.
	DisableContentFilter bool
}

// DefaultGate returns the shipped thresholds.
func DefaultGate() Gate {
	return Gate{MinSteps: MinSteps, MaxNotes: MaxNotes, Similar: SimilarThreshold}
}

func (g Gate) minSteps() int {
	if g.MinSteps <= 0 {
		return MinSteps
	}
	return g.MinSteps
}

func (g Gate) maxNotes() int {
	if g.MaxNotes <= 0 {
		return MaxNotes
	}
	return g.MaxNotes
}

func (g Gate) similarity() float64 {
	if g.Similar <= 0 {
		return SimilarThreshold
	}
	return g.Similar
}

// contentFilter reports whether the narration and credential checks run.
func (g Gate) contentFilter() bool {
	return !g.DisableContentFilter
}

// Admits reports whether a turn is worth a model call at all. It is the
// cheap half of extraction: no tokens, no latency.
func (g Gate) Admits(turn Turn) bool {
	if len(turn.Steps) < g.minSteps() {
		return false
	}
	consequential := false
	for _, step := range turn.Steps {
		if importantTools[step.Name] && !step.IsError {
			consequential = true
		}
		// The agent already chose to record something this turn; a second
		// pass would only restate it.
		if step.Name == ToolName {
			return false
		}
	}
	return consequential
}

// extractionTimeout bounds the one model call per qualifying turn.
const extractionTimeout = 45 * time.Second

// importantTools are the tools whose use means the turn did something to
// the repository, as opposed to only looking at it.
var importantTools = map[string]bool{
	"bash":      true,
	"edit":      true,
	"multiedit": true,
	"write":     true,
}

// Step is one tool call a turn made, condensed to what a reader needs.
type Step struct {
	Name    string
	Input   string
	Result  string
	IsError bool
}

// Turn is the finished turn extraction considers.
type Turn struct {
	Prompt string
	Reply  string
	Steps  []Step
}

// Candidate is one note the extracting model proposed.
type Candidate struct {
	Name    string `json:"name"`
	Body    string `json:"body"`
	Replace bool   `json:"replace"`
}

// Result reports what one extraction did, for logs and tests.
type Result struct {
	Considered bool
	Saved      []string
	Dropped    []string
	// Refused names notes the credential guard stopped before storage,
	// by slug. A refusal is a security decision, not a dedupe decision,
	// so it is counted apart from Dropped and logged at warning level.
	Refused []string
	// Filtered names notes dropped as narration about the turn rather
	// than a fact about the project. It is a quality decision, not a
	// security one, so it is not logged as a refusal.
	Filtered []string
	Reason   string
}

// Extractor turns finished turns into notes. It calls a model only for
// turns that did consequential work, so ordinary conversation costs
// nothing.
type Extractor struct {
	stores   *Stores
	messages message.Service
	model    func(ctx context.Context) (fantasy.LanguageModel, string, error)
	// call performs the one-shot model request. It is a field so tests can
	// drive extraction without a provider; nil means use the model call.
	call func(ctx context.Context, prompt string) (string, error)
	// gate is the keep/discard policy. It is a field so the evaluation
	// harness can score candidate thresholds against the same code path
	// that ships.
	gate Gate
	now  func() time.Time

	mu       sync.Mutex
	inFlight map[string]bool
	// considered records the last turn each session offered, so a retried
	// or replayed completion does not extract twice.
	considered map[string]string
}

// NewExtractor returns an extractor over the stores. model resolves the
// small model lazily, because credentials and selection change while the
// app runs; a nil resolver disables model calls and extraction becomes a
// no-op.
func NewExtractor(stores *Stores, messages message.Service, model func(ctx context.Context) (fantasy.LanguageModel, string, error)) *Extractor {
	return &Extractor{
		stores:     stores,
		messages:   messages,
		model:      model,
		gate:       DefaultGate(),
		now:        time.Now,
		inFlight:   map[string]bool{},
		considered: map[string]string{},
	}
}

// Trigger is the end-of-turn signal extraction reacts to.
type Trigger struct {
	SessionID string
	// MessageID is the final assistant message; it makes a repeated
	// completion for the same turn a no-op.
	MessageID string
	// Failed and Cancelled turns are not worth remembering: they did not
	// establish anything true.
	Failed    bool
	Cancelled bool
}

// Consider extracts notes from the turn that just finished. It returns
// without a model call for turns that are not worth one, and never
// returns an error for an expected outcome: memory must not break a run.
func (e *Extractor) Consider(ctx context.Context, trigger Trigger) (Result, error) {
	if e == nil || e.stores == nil || e.messages == nil {
		return Result{Reason: "no extractor"}, nil
	}
	if trigger.Failed || trigger.Cancelled || trigger.SessionID == "" {
		return Result{Reason: "turn did not establish anything"}, nil
	}

	e.mu.Lock()
	if e.inFlight[trigger.SessionID] || (trigger.MessageID != "" && e.considered[trigger.SessionID] == trigger.MessageID) {
		e.mu.Unlock()
		return Result{Reason: "already considered"}, nil
	}
	e.inFlight[trigger.SessionID] = true
	e.mu.Unlock()
	defer func() {
		e.mu.Lock()
		delete(e.inFlight, trigger.SessionID)
		if trigger.MessageID != "" {
			e.considered[trigger.SessionID] = trigger.MessageID
		}
		e.mu.Unlock()
	}()

	msgs, err := e.messages.List(ctx, trigger.SessionID)
	if err != nil {
		return Result{}, fmt.Errorf("Failed to read the session for memory extraction: %w", err)
	}
	turn := LastTurn(msgs)
	if !e.gate.Admits(turn) {
		return Result{Reason: "turn did work but nothing durable"}, nil
	}

	ctx, cancel := context.WithTimeout(ctx, extractionTimeout)
	defer cancel()

	notes, err := e.distill(ctx, turn)
	if err != nil {
		return Result{Considered: true}, err
	}

	result := Result{Considered: true}
	for _, note := range notes {
		name := Slug(note.Name)
		if err := knowledge.ValidateName(name); err != nil {
			result.Dropped = append(result.Dropped, note.Name+": invalid name")
			continue
		}
		body := strings.TrimSpace(note.Body)
		if body == "" {
			result.Dropped = append(result.Dropped, name+": empty body")
			continue
		}
		if len(body) > MaxBody {
			body = body[:MaxBody]
		}
		if e.gate.contentFilter() {
			if kind, found := DetectSecret(body); found {
				result.Refused = append(result.Refused, name)
				result.Dropped = append(result.Dropped, name+": looked like a "+string(kind))
				slog.Warn("Memory refused a note that looked like a credential",
					"name", name, "kind", string(kind), "session", trigger.SessionID)
				continue
			}
			if narration, why := IsNarration(body); narration {
				result.Filtered = append(result.Filtered, name)
				result.Dropped = append(result.Dropped, name+": "+why)
				continue
			}
		}
		scope := e.scopeFor(note)
		if reason := e.duplicate(scope, name, body, note.Replace); reason != "" {
			result.Dropped = append(result.Dropped, name+": "+reason)
			continue
		}
		write := e.stores.Save
		if note.Replace {
			write = e.stores.Replace
		}
		if _, err := write(scope, name, body); err != nil {
			result.Dropped = append(result.Dropped, name+": "+err.Error())
			continue
		}
		result.Saved = append(result.Saved, name)
		slog.Info("Memory captured a note from a finished turn", "name", name, "scope", scope, "session", trigger.SessionID)
	}
	return result, nil
}

// scopeFor picks where a candidate belongs. A note the model marked as
// about the user rather than the repository goes global; everything else
// stays with the repository.
func (e *Extractor) scopeFor(note Candidate) Scope {
	if strings.Contains(strings.ToLower(note.Name), "global") || strings.Contains(strings.ToLower(note.Body), "every repository") {
		return ScopeGlobal
	}
	return ScopeRepo
}

// duplicate reports why a candidate should not be stored, or "" when it
// should. Two notes that say the same thing under different names are the
// failure mode this exists to prevent.
func (e *Extractor) duplicate(scope Scope, name, body string, replace bool) string {
	docs, err := e.stores.Documents(scope)
	if err == nil {
		for _, doc := range docs {
			if doc.Name == name || Superseded(doc.Name) {
				continue
			}
			if SimilarAt(body, doc.Body, e.gate.similarity()) {
				return "same as existing note " + doc.Name
			}
		}
	}
	if e.stores.Has(scope, name) && !replace {
		return "name taken; a replace was not requested"
	}
	return ""
}

// trip reports whether a turn is worth a model call under the shipped
// gate. It is kept for callers that do not carry a Gate.
func trip(turn Turn) bool {
	return DefaultGate().Admits(turn)
}

// LastTurn condenses a session transcript into the turn that just ended:
// the last user message, everything the agent did after it, and its final
// reply.
func LastTurn(msgs []message.Message) Turn {
	start := 0
	for i := len(msgs) - 1; i >= 0; i-- {
		if msgs[i].Role == message.User {
			start = i
			break
		}
	}
	turn := Turn{}
	for _, msg := range msgs[start:] {
		switch msg.Role {
		case message.User:
			if text := strings.TrimSpace(msg.Content().Text); text != "" {
				turn.Prompt = text
			}
		case message.Assistant:
			if text := strings.TrimSpace(msg.Content().Text); text != "" {
				turn.Reply = text
			}
			for _, part := range msg.Parts {
				call, ok := part.(message.ToolCall)
				if !ok {
					continue
				}
				turn.Steps = append(turn.Steps, Step{Name: call.Name, Input: truncate(call.Input, 400)})
			}
		case message.Tool:
			for _, part := range msg.Parts {
				result, ok := part.(message.ToolResult)
				if !ok {
					continue
				}
				// Attach the result to the call it answers, so a reader can
				// see what a command actually printed.
				for i := range turn.Steps {
					if turn.Steps[i].Name == result.Name && turn.Steps[i].Result == "" {
						turn.Steps[i].Result = truncate(result.Content, 300)
						turn.Steps[i].IsError = result.IsError
						break
					}
				}
			}
		}
	}
	return turn
}

// digest renders a turn for the extracting model: small enough for the
// cheap model, complete enough to judge what was learned.
func digest(turn Turn, known string) string {
	var b strings.Builder
	fmt.Fprintf(&b, "User asked:\n%s\n\n", truncate(turn.Prompt, 2000))
	b.WriteString("Agent did:\n")
	for _, step := range turn.Steps {
		status := "ok"
		if step.IsError {
			status = "failed"
		}
		fmt.Fprintf(&b, "- %s (%s) %s\n", step.Name, status, oneLine(step.Input, 300))
		if step.Result != "" {
			fmt.Fprintf(&b, "  -> %s\n", oneLine(step.Result, 300))
		}
	}
	if turn.Reply != "" {
		fmt.Fprintf(&b, "\nAgent replied:\n%s\n", truncate(turn.Reply, 2000))
	}
	if known != "" {
		fmt.Fprintf(&b, "\nAlready remembered (do not restate):\n%s\n", known)
	}
	return b.String()
}

const extractSystem = `You maintain durable memory for a coding agent that works in one repository. From one finished turn you extract notes that will still be true and useful next week, and that a competent engineer could not get by reading the code.

Rules, in order of importance:
- Most turns produce nothing. Returning {"notes": []} is the normal, correct answer.
- A note must be (a) durable, not a status, plan or progress report; (b) non-obvious, not something the code or docs already say; (c) actionable, something that changes what an agent does next time.
- Never store secrets, tokens, credentials, customer data, or anything the user asked to keep out.
- Never store what the turn did ("fixed the parser", "ran the tests"). Store what was learned ("tests need -count=1 because results are cached").
- One fact per note. Name is a lowercase slug with dashes, at most 64 characters. Body is short markdown: what is true, where, and why it matters, at most 800 characters.
- If a note already exists on the same subject, do not restate it. If this turn proved an existing note wrong, return that note's exact name with a corrected body and "replace": true.
- Set "replace": false for new notes.

Answer with JSON only, no prose and no code fence:
{"notes": [{"name": "slug", "body": "markdown", "replace": false}]}`

// distill asks the small model for candidate notes. A failure here is
// logged as a skipped extraction, never surfaced to the user.
func (e *Extractor) distill(ctx context.Context, turn Turn) ([]Candidate, error) {
	call := e.call
	if call == nil {
		if e.model == nil {
			return nil, nil
		}
		call = func(ctx context.Context, prompt string) (string, error) {
			return e.modelCall(ctx, prompt)
		}
	}
	raw, err := call(ctx, digest(turn, e.stores.Index(40, 4000)))
	if err != nil {
		return nil, err
	}
	notes, err := parseNotes(strings.TrimSpace(raw))
	if err != nil {
		return nil, fmt.Errorf("memory extraction returned unreadable notes: %w", err)
	}
	if limit := e.gate.maxNotes(); len(notes) > limit {
		notes = notes[:limit]
	}
	return notes, nil
}

// modelCall asks the small model for candidate notes in one request with
// no tools and a small output budget.
func (e *Extractor) modelCall(ctx context.Context, prompt string) (string, error) {
	model, _, err := e.model(ctx)
	if err != nil {
		return "", fmt.Errorf("no model for memory extraction: %w", err)
	}
	if model == nil {
		return "", nil
	}
	oneShot := fantasy.NewAgent(
		model,
		fantasy.WithSystemPrompt(extractSystem),
		fantasy.WithMaxOutputTokens(800),
		fantasy.WithUserAgent("star-memory"),
	)
	resp, err := oneShot.Stream(ctx, fantasy.AgentStreamCall{Prompt: prompt})
	if err != nil {
		return "", fmt.Errorf("memory extraction call failed: %w", err)
	}
	return resp.Response.Content.Text(), nil
}

// parseNotes reads the model's JSON, tolerating a code fence or a stray
// sentence around it.
func parseNotes(raw string) ([]Candidate, error) {
	raw = strings.TrimSpace(raw)
	if fenced := fencedBlock(raw); fenced != "" {
		raw = fenced
	}
	if !strings.HasPrefix(raw, "{") {
		start, end := strings.Index(raw, "{"), strings.LastIndex(raw, "}")
		if start < 0 || end <= start {
			return nil, errors.New("no JSON object")
		}
		raw = raw[start : end+1]
	}
	var payload struct {
		Notes []Candidate `json:"notes"`
	}
	if err := json.Unmarshal([]byte(raw), &payload); err != nil {
		return nil, err
	}
	return payload.Notes, nil
}

func fencedBlock(text string) string {
	start := strings.Index(text, "```")
	if start < 0 {
		return ""
	}
	rest := text[start+3:]
	rest = strings.TrimPrefix(rest, "json")
	end := strings.Index(rest, "```")
	if end < 0 {
		return ""
	}
	return strings.TrimSpace(rest[:end])
}

func bodySummary(body string) string {
	line := strings.TrimSpace(strings.SplitN(strings.TrimSpace(body), "\n", 2)[0])
	return strings.TrimLeft(line, "# ")
}

func oneLine(text string, max int) string {
	return truncate(strings.Join(strings.Fields(text), " "), max)
}
