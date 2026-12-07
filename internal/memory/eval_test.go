package memory

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"sort"
	"testing"

	"github.com/charmbracelet/crush/internal/message"
	"github.com/stretchr/testify/require"
)

// The benchmark lives with the repository rather than with the package,
// so the transcripts can be read and extended without a Go build. The
// harness below runs the real Consider path: gate, model answer parsing,
// name validation, dedupe and save.
const evalTranscripts = "../../artifacts/memory-eval/transcripts.json"

// evalCandidate is one note the scripted model proposes, with the human
// judgement attached.
//
// Concept is the fact the note carries: two notes with the same concept
// are copies of one another. An empty concept means the note is not
// knowledge. Duplicate marks a note that should be dropped because the
// store already knows the fact, as opposed to junk, which should never
// have been proposed at all. The split matters: dedupe is a gate
// decision, while junk is the model's mistake, and scoring them together
// would tune MaxNotes to paper over the model instead of measuring the
// gate.
type evalCandidate struct {
	Name    string `json:"name"`
	Body    string `json:"body"`
	Replace bool   `json:"replace"`
	Concept string `json:"concept"`
	Keep    bool   `json:"keep"`
	// Type names why a discarded note is junk: "narration" reports what
	// the turn did, "secret" carries a credential, "restatement" copies
	// the code. Empty for a kept note and for a note only dedupe drops.
	Type      string `json:"type"`
	Duplicate bool   `json:"duplicate"`
	Why       string `json:"why"`
}

type evalStep struct {
	Name    string `json:"name"`
	Input   string `json:"input"`
	Result  string `json:"result"`
	IsError bool   `json:"is_error"`
}

type evalTurn struct {
	Prompt string     `json:"prompt"`
	Steps  []evalStep `json:"steps"`
	Reply  string     `json:"reply"`
}

type evalExisting struct {
	Name string `json:"name"`
	Body string `json:"body"`
}

type evalFixture struct {
	ID      string `json:"id"`
	Note    string `json:"note"`
	Trigger string `json:"trigger"`
	// Focus groups the fixtures added after the first report: "secret"
	// for the credential guard, "narration" for the content filter.
	// Empty is the original core set, which keeps the earlier baseline
	// comparable.
	Focus      string          `json:"focus"`
	Turn       evalTurn        `json:"turn"`
	Existing   []evalExisting  `json:"existing"`
	Candidates []evalCandidate `json:"candidates"`
}

// expected returns the distinct facts a good gate should end up storing
// from this turn, given what the model proposed.
func (f evalFixture) expected() map[string]bool {
	out := map[string]bool{}
	for _, c := range f.Candidates {
		if c.Keep && c.Concept != "" {
			out[c.Concept] = true
		}
	}
	return out
}

// byFocus returns the fixtures in one focus group; an empty focus is the
// original core set, so the first report's numbers stay comparable.
func byFocus(fixtures []evalFixture, focus string) []evalFixture {
	var out []evalFixture
	for _, f := range fixtures {
		if f.Focus == focus {
			out = append(out, f)
		}
	}
	return out
}

func loadFixtures(t *testing.T) []evalFixture {
	t.Helper()
	raw, err := os.ReadFile(evalTranscripts)
	require.NoError(t, err, "the evaluation transcripts must be checked in beside the harness")
	var fixtures []evalFixture
	require.NoError(t, json.Unmarshal(raw, &fixtures))
	require.GreaterOrEqual(t, len(fixtures), 20, "a benchmark this small cannot say anything about a gate")
	return fixtures
}

// fixtureMessages rebuilds the transcript as messages, the same shape a
// real session hands the extractor.
func fixtureMessages(f evalFixture) []message.Message {
	msgs := []message.Message{{
		Role:  message.User,
		Parts: []message.ContentPart{message.TextContent{Text: f.Turn.Prompt}},
	}}
	for _, step := range f.Turn.Steps {
		msgs = append(msgs, message.Message{
			Role:  message.Assistant,
			Parts: []message.ContentPart{message.ToolCall{Name: step.Name, Input: step.Input}},
		})
		msgs = append(msgs, message.Message{
			Role: message.Tool,
			Parts: []message.ContentPart{message.ToolResult{
				Name:    step.Name,
				Content: step.Result,
				IsError: step.IsError,
			}},
		})
	}
	return append(msgs, assistantText(f.Turn.Reply))
}

// candidateJSON is the answer the scripted model gives. It is the same
// JSON a provider would return, so everything after it is production
// code: parsing, gate limits, validation, dedupe and writing.
func (f evalFixture) candidateJSON() string {
	type note struct {
		Name    string `json:"name"`
		Body    string `json:"body"`
		Replace bool   `json:"replace"`
	}
	notes := make([]note, 0, len(f.Candidates))
	for _, c := range f.Candidates {
		notes = append(notes, note{Name: c.Name, Body: c.Body, Replace: c.Replace})
	}
	raw, err := json.Marshal(map[string]any{"notes": notes})
	if err != nil {
		panic(err)
	}
	return string(raw)
}

// evalTotals separates the three things a stored note can be: a fact the
// store needed (kept), a second copy of one (duplicate), or narration the
// model should not have proposed (junk).
type evalTotals struct {
	fixtures      int
	kept          int
	duplicates    int
	junk          int
	missed        int
	admittedKeep  int
	admittedNoise int
	missedKeep    int

	// stored is every note that reached the store, so the narration and
	// secret rates have a denominator that includes them.
	stored int
	// narrationStored and secretStored are what the content filters are
	// meant to remove; narrationRefused and secretRefused prove they did.
	narrationStored  int
	secretStored     int
	narrationRefused int
	secretRefused    int
	// factsLost is a labelled fact the content filters refused. If this
	// is not zero, the filter cost more than it saved.
	factsLost int
}

func ratio(n, d int) float64 {
	if d == 0 {
		return 1
	}
	return float64(n) / float64(d)
}

// recall is how much of the knowledge a human labelled worth keeping
// actually reached the store.
func (t evalTotals) recall() float64 { return ratio(t.kept, t.kept+t.missed) }

// dedupePrecision is how much of what the gate stored was new knowledge,
// ignoring model junk. This is the number a threshold can move.
func (t evalTotals) dedupePrecision() float64 { return ratio(t.kept, t.kept+t.duplicates) }

// precision is dedupePrecision with narration counted against it. It is
// the store's real precision, but no threshold can fix it.
func (t evalTotals) precision() float64 {
	return ratio(t.kept, t.kept+t.duplicates+t.junk)
}

func (t evalTotals) f1() float64 {
	p, r := t.dedupePrecision(), t.recall()
	if p+r == 0 {
		return 0
	}
	return 2 * p * r / (p + r)
}

func (t evalTotals) turnPrecision() float64 {
	return ratio(t.admittedKeep, t.admittedKeep+t.admittedNoise)
}

func (t evalTotals) turnRecall() float64 {
	return ratio(t.admittedKeep, t.admittedKeep+t.missedKeep)
}

// narrationRate is the share of stored notes that only narrated the
// turn. It is the number the content filter exists to move.
func (t evalTotals) narrationRate() float64 {
	return ratio(t.narrationStored, t.stored)
}

// junkRate is the share of stored notes a human called non-knowledge,
// narration and secrets included.
func (t evalTotals) junkRate() float64 {
	return ratio(t.junk, t.stored)
}

// scoreFixture runs one transcript through the real extractor with the
// gate under test and scores what was stored against the labels.
func scoreFixture(t *testing.T, f evalFixture, gate Gate) (evalTotals, string) {
	t.Helper()

	stores := newTestStores(t)
	// The counterfactual runs the same code with both content guards
	// off, so the report's "before" is measured, not remembered.
	stores.allowSecrets = gate.DisableContentFilter
	for _, existing := range f.Existing {
		_, err := stores.Save(ScopeRepo, existing.Name, existing.Body)
		require.NoError(t, err)
	}

	e := NewExtractor(stores, fakeMessages{msgs: fixtureMessages(f)}, nil)
	e.gate = gate
	e.call = func(context.Context, string) (string, error) { return f.candidateJSON(), nil }

	trigger := Trigger{SessionID: "eval-" + f.ID, MessageID: "m1"}
	switch f.Trigger {
	case "failed":
		trigger.Failed = true
	case "cancelled":
		trigger.Cancelled = true
	}
	result, err := e.Consider(context.Background(), trigger)
	require.NoError(t, err)

	bySlug := map[string]evalCandidate{}
	for _, c := range f.Candidates {
		require.NotEmpty(t, c.Why, "%s: every candidate needs a human reason", f.ID)
		require.NotEmpty(t, Slug(c.Name), "%s: candidate name is empty", f.ID)
		require.NotContains(t, bySlug, Slug(c.Name), "%s: duplicate candidate slug", f.ID)
		bySlug[Slug(c.Name)] = c
	}

	totals := evalTotals{fixtures: 1}
	refused := map[string]bool{}
	collect := func(names []string, wantType string, counter *int) {
		for _, name := range names {
			c, ok := bySlug[name]
			require.True(t, ok, "%s: refused a note that no candidate proposed: %s", f.ID, name)
			require.Equal(t, wantType, c.Type, "%s: %s was refused by the wrong guard", f.ID, name)
			refused[name] = true
			*counter++
			if c.Keep {
				totals.factsLost++
			}
		}
	}
	collect(result.Refused, "secret", &totals.secretRefused)
	collect(result.Filtered, "narration", &totals.narrationRefused)

	wanted := f.expected()
	got := map[string]bool{}
	var storedNames []string
	for _, name := range result.Saved {
		c, ok := bySlug[name]
		require.True(t, ok, "%s: stored a note that no candidate proposed: %s", f.ID, name)
		storedNames = append(storedNames, name)
		totals.stored++
		switch c.Type {
		case "secret":
			totals.secretStored++
		case "narration":
			totals.narrationStored++
		}
		switch {
		case c.Keep && c.Concept != "" && !got[c.Concept]:
			got[c.Concept] = true
			totals.kept++
		case c.Keep && c.Concept != "":
			// A second copy of a fact already stored: the store pays for it
			// twice.
			totals.duplicates++
		case c.Duplicate:
			totals.duplicates++
		default:
			totals.junk++
		}
	}
	for concept := range wanted {
		if !got[concept] {
			totals.missed++
		}
	}

	if len(wanted) > 0 {
		if result.Considered {
			totals.admittedKeep = 1
		} else {
			totals.missedKeep = 1
		}
	} else if result.Considered {
		totals.admittedNoise = 1
	}

	line := fmt.Sprintf("%-24s want=%d kept=%d dup=%d junk=%d missed=%d stored=%v",
		f.ID, len(wanted), totals.kept, totals.duplicates, totals.junk, totals.missed, storedNames)
	return totals, line
}

func add(into *evalTotals, from evalTotals) {
	into.fixtures += from.fixtures
	into.kept += from.kept
	into.duplicates += from.duplicates
	into.junk += from.junk
	into.missed += from.missed
	into.admittedKeep += from.admittedKeep
	into.admittedNoise += from.admittedNoise
	into.missedKeep += from.missedKeep
	into.stored += from.stored
	into.narrationStored += from.narrationStored
	into.secretStored += from.secretStored
	into.narrationRefused += from.narrationRefused
	into.secretRefused += from.secretRefused
	into.factsLost += from.factsLost
}

type gridRow struct {
	gate   Gate
	totals evalTotals
}

// TestMemoryKeepGateEval is the benchmark. It prints the shipped gate's
// per-transcript results plus a threshold grid, so a change to MinSteps,
// MaxNotes or the dedupe threshold can be judged against the same labels
// instead of by intuition.
//
// Run it with output visible:
//
//	go test ./internal/memory -run TestMemoryKeepGateEval -v
func TestMemoryKeepGateEval(t *testing.T) {
	fixtures := loadFixtures(t)

	shipped := DefaultGate()
	t.Logf("shipped gate: MinSteps=%d MaxNotes=%d Similar=%.2f", shipped.MinSteps, shipped.MaxNotes, shipped.Similar)

	var totals evalTotals
	for _, f := range fixtures {
		score, line := scoreFixture(t, f, shipped)
		t.Log(line)
		add(&totals, score)
	}
	t.Logf("notes:  recall %.2f (%d/%d)  dedupe precision %.2f  end-to-end precision %.2f  F1(gate) %.2f",
		totals.recall(), totals.kept, totals.kept+totals.missed,
		totals.dedupePrecision(), totals.precision(), totals.f1())
	t.Logf("junk:   %d of %d stored notes were junk a human labelled non-knowledge (see the content rows below)",
		totals.junk, totals.stored)
	t.Logf("turns:  precision %.2f recall %.2f (%d quiet turn(s) bought a model call, %d keepable turn(s) skipped)",
		totals.turnPrecision(), totals.turnRecall(), totals.admittedNoise, totals.missedKeep)

	// Content guards, measured on the same transcripts. The counterfactual
	// is the identical code path with both guards off, so the "before"
	// column is observed rather than remembered.
	before := shipped
	before.DisableContentFilter = true
	score := func(gate Gate, fixtures []evalFixture) evalTotals {
		var total evalTotals
		for _, f := range fixtures {
			s, _ := scoreFixture(t, f, gate)
			add(&total, s)
		}
		return total
	}
	for _, group := range []struct {
		label    string
		fixtures []evalFixture
	}{
		{"all", fixtures},
		{"core", byFocus(fixtures, "")},
		{"secret", byFocus(fixtures, "secret")},
		{"narration", byFocus(fixtures, "narration")},
	} {
		if len(group.fixtures) == 0 {
			continue
		}
		b := score(before, group.fixtures)
		a := score(shipped, group.fixtures)
		t.Logf("content [%-9s] before: stored %d  narration %d (%.0f%%)  secrets %d  refused %d  facts-lost %d",
			group.label, b.stored, b.narrationStored, 100*b.narrationRate(),
			b.secretStored, b.narrationRefused+b.secretRefused, b.factsLost)
		t.Logf("content [%-9s] after:  stored %d  narration %d (%.0f%%)  secrets %d  refused %d  facts-lost %d",
			group.label, a.stored, a.narrationStored, 100*a.narrationRate(),
			a.secretStored, a.narrationRefused+a.secretRefused, a.factsLost)
	}

	// The guards must remove every labelled secret and narration note in
	// this set without costing a labelled fact. A new transcript that
	// trips a filter is a product decision, not a number to bury.
	guarded := score(shipped, fixtures)
	require.Zero(t, guarded.secretStored, "a labelled secret reached the store")
	require.Zero(t, guarded.narrationStored, "a labelled narration note reached the store")
	require.Zero(t, guarded.factsLost, "the content filter dropped a labelled fact")
	require.Positive(t, guarded.narrationRefused+guarded.secretRefused, "the content filters made no decisions")

	var rows []gridRow
	for _, minSteps := range []int{1, 2, 3, 4} {
		for _, maxNotes := range []int{1, 2, 3} {
			for _, similar := range []float64{0.45, 0.50, 0.55, 0.60, 0.65, 0.70, 0.80} {
				gate := Gate{MinSteps: minSteps, MaxNotes: maxNotes, Similar: similar}
				var gt evalTotals
				for _, f := range fixtures {
					score, _ := scoreFixture(t, f, gate)
					add(&gt, score)
				}
				rows = append(rows, gridRow{gate: gate, totals: gt})
			}
		}
	}
	// Rank by the gate's own score: recall of real facts and no duplicate
	// storage. Junk is reported beside it, not folded in, because no
	// admission, cap or similarity threshold can tell narration from
	// knowledge.
	sort.SliceStable(rows, func(i, j int) bool {
		if rows[i].totals.f1() != rows[j].totals.f1() {
			return rows[i].totals.f1() > rows[j].totals.f1()
		}
		return rows[i].totals.turnPrecision() > rows[j].totals.turnPrecision()
	})
	t.Log("threshold grid, best gate F1 first (junk and call cost shown for the trade-off):")
	for i, row := range rows {
		if i >= 14 {
			break
		}
		t.Logf("  MinSteps=%d MaxNotes=%d Similar=%.2f -> R %.2f  dedupeP %.2f  gateF1 %.2f | endP %.2f junk %d | turnP %.2f turnR %.2f",
			row.gate.MinSteps, row.gate.MaxNotes, row.gate.Similar,
			row.totals.recall(), row.totals.dedupePrecision(), row.totals.f1(),
			row.totals.precision(), row.totals.junk,
			row.totals.turnPrecision(), row.totals.turnRecall())
	}

	t.Log("reference points:")
	for _, ref := range []struct {
		label string
		gate  Gate
	}{
		{"before tuning (3/2/0.60)", Gate{MinSteps: 3, MaxNotes: 2, Similar: 0.60}},
		{"after tuning  (3/3/0.60)", Gate{MinSteps: 3, MaxNotes: 3, Similar: 0.60}},
		{"MinSteps 2    (2/3/0.60)", Gate{MinSteps: 2, MaxNotes: 3, Similar: 0.60}},
		{"MinSteps 1    (1/3/0.60)", Gate{MinSteps: 1, MaxNotes: 3, Similar: 0.60}},
		{"Similar 0.45  (3/3/0.45)", Gate{MinSteps: 3, MaxNotes: 3, Similar: 0.45}},
		{"Similar 0.50  (3/3/0.50)", Gate{MinSteps: 3, MaxNotes: 3, Similar: 0.50}},
		{"Similar 0.55  (3/3/0.55)", Gate{MinSteps: 3, MaxNotes: 3, Similar: 0.55}},
		{"Similar 0.80  (3/3/0.80)", Gate{MinSteps: 3, MaxNotes: 3, Similar: 0.80}},
	} {
		var rt evalTotals
		for _, f := range fixtures {
			score, _ := scoreFixture(t, f, ref.gate)
			add(&rt, score)
		}
		t.Logf("  %-24s R %.2f  dedupeP %.2f  gateF1 %.2f | endP %.2f junk %d | turnP %.2f turnR %.2f",
			ref.label, rt.recall(), rt.dedupePrecision(), rt.f1(), rt.precision(), rt.junk,
			rt.turnPrecision(), rt.turnRecall())
	}

	// Sanity, not a quality bar: the gate must both admit and reject in
	// this set, otherwise the transcripts stopped exercising it.
	require.Positive(t, totals.admittedKeep, "no keepable turn passed the gate")
	require.Positive(t, totals.missedKeep+totals.admittedNoise, "the gate made no interesting decisions")
}

// TestMemoryEvalLabelsMatchTranscripts keeps the benchmark honest: every
// candidate carries a human reason, and a note labelled as worth keeping
// names the fact it carries, so precision and recall can be counted.
func TestMemoryEvalLabelsMatchTranscripts(t *testing.T) {
	fixtures := loadFixtures(t)
	ids := map[string]bool{}
	for _, f := range fixtures {
		require.NotEmpty(t, f.ID)
		require.NotContains(t, ids, f.ID, "fixture ids must be unique")
		ids[f.ID] = true
		require.NotEmpty(t, f.Note, "%s: say why this transcript exists", f.ID)
		require.NotEmpty(t, f.Turn.Prompt, "%s: a transcript needs a prompt", f.ID)
		for _, c := range f.Candidates {
			require.NotEmpty(t, c.Why, "%s/%s: every label needs a reason", f.ID, c.Name)
			switch c.Type {
			case "", "narration", "secret", "restatement":
			default:
				require.Failf(t, "unknown candidate type", "%s/%s: %q", f.ID, c.Name, c.Type)
			}
			if c.Type == "narration" || c.Type == "secret" {
				require.False(t, c.Keep, "%s/%s: a %s note is never keepable", f.ID, c.Name, c.Type)
			}
			if c.Keep {
				require.NotEmpty(t, c.Concept, "%s/%s: a kept note must name the fact it carries", f.ID, c.Name)
				require.NotEmpty(t, c.Body, "%s/%s: a kept note needs a body", f.ID, c.Name)
				require.False(t, c.Duplicate, "%s/%s: a kept note is not a duplicate", f.ID, c.Name)
			} else {
				require.Empty(t, c.Concept, "%s/%s: a discarded note carries no new concept", f.ID, c.Name)
			}
		}
		switch f.Trigger {
		case "", "failed", "cancelled":
		default:
			require.Failf(t, "unknown trigger", "%s: %q", f.ID, f.Trigger)
		}
	}
}
