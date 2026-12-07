package memory

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"time"

	"github.com/charmbracelet/crush/internal/knowledge"
)

// usageFileName is the ledger beside the notes. It lives in the same
// directory as the markdown files so it travels with the scope, but it is
// not an entry: the knowledge store only reads *.md, so `star knowledge`,
// search and the dialog all ignore it.
const usageFileName = ".usage.json"

// AgeState is where a note sits on the ageing curve.
//
// Active notes are in the session index and in use. Fading notes are in
// the index but idle, and the dialog says so. Retired notes are out of
// the index: they cost no prompt tokens, but the file is untouched and
// `memory search` and `memory get` still find them. Reading a note resets
// its clock, so use is what keeps it.
type AgeState string

const (
	// AgeActive means the note was touched recently.
	AgeActive AgeState = "active"
	// AgeFading means the note has been idle longer than FadeAfter but is
	// still cheap enough to keep in the session index.
	AgeFading AgeState = "fading"
	// AgeRetired means the note has been idle past its retirement limit
	// and is no longer listed in the session prompt.
	AgeRetired AgeState = "retired"
)

// AgePolicy decides when a note fades and when it retires. The windows
// are deliberately long: a single quiet week must never retire a note,
// because a note that matters can easily go a month without being read.
//
// A note that has been read at least once is given a longer retirement
// window than one that never has. That is the honest ordering: proven
// usefulness buys patience, while a note nobody has ever opened is the
// one most likely to be noise.
type AgePolicy struct {
	// FadeAfter is when an idle note starts being labelled as fading.
	FadeAfter time.Duration
	// RetireUnusedAfter is when a note that was never read leaves the
	// session index.
	RetireUnusedAfter time.Duration
	// RetireUsedAfter is when a note that has been read at least once
	// leaves the session index.
	RetireUsedAfter time.Duration
}

// DefaultAgePolicy is the shipped policy. It is documented in
// docs/memory.md and shown in the /memory dialog, so a fading note always
// has an explanation the user can check.
var DefaultAgePolicy = AgePolicy{
	FadeAfter:         30 * 24 * time.Hour,
	RetireUnusedAfter: 90 * 24 * time.Hour,
	RetireUsedAfter:   180 * 24 * time.Hour,
}

// Usage is what the ledger knows about one note.
type Usage struct {
	// Created is when the note first appeared. For a note that predates
	// the ledger it is the file's modification time, so old notes age
	// from their real date instead of from the upgrade.
	Created time.Time `json:"created"`
	// LastWritten is the last save or replace of the note.
	LastWritten time.Time `json:"last_written,omitempty"`
	// LastUsed is the last time the note was opened by the agent or by a
	// person in the dialog.
	LastUsed time.Time `json:"last_used,omitempty"`
	// Reads counts those openings.
	Reads int `json:"reads,omitempty"`
}

// activity is the most recent thing that happened to a note. Ageing is
// measured from here, so editing a note keeps it current without a read.
func (u Usage) activity() time.Time {
	newest := u.Created
	for _, t := range []time.Time{u.LastWritten, u.LastUsed} {
		if t.After(newest) {
			newest = t
		}
	}
	return newest
}

// NoteAge is a note's ageing state, ready to explain.
type NoteAge struct {
	State       AgeState
	Idle        time.Duration
	FadeAfter   time.Duration
	RetireAfter time.Duration
	Reads       int
	LastUsed    time.Time
}

type usageLedger struct {
	Version int              `json:"version"`
	Notes   map[string]Usage `json:"notes"`
}

func usagePath(store *knowledge.Store) string {
	return filepath.Join(store.Dir(), usageFileName)
}

// loadUsage reads the ledger for one store. A missing or unreadable
// ledger is an empty one: ageing must never break memory reads, and the
// worst case is a note treated as never used.
func (s *Stores) loadUsage(store *knowledge.Store) map[string]Usage {
	return readUsageFile(usagePath(store))
}

func readUsageFile(path string) map[string]Usage {
	data, err := os.ReadFile(path)
	if err != nil {
		return map[string]Usage{}
	}
	var ledger usageLedger
	if err := json.Unmarshal(data, &ledger); err != nil || ledger.Notes == nil {
		return map[string]Usage{}
	}
	return ledger.Notes
}

// writeUsageFile replaces the ledger atomically, so a reader never sees a
// half-written one and a crash leaves the previous ledger intact.
func writeUsageFile(path string, notes map[string]Usage) error {
	if notes == nil {
		notes = map[string]Usage{}
	}
	data, err := json.MarshalIndent(usageLedger{Version: 1, Notes: notes}, "", "  ")
	if err != nil {
		return err
	}
	data = append(data, '\n')
	dir := filepath.Dir(path)
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return err
	}
	tmp, err := os.CreateTemp(dir, ".usage-*.json")
	if err != nil {
		return err
	}
	tmpName := tmp.Name()
	defer os.Remove(tmpName)
	if _, err := tmp.Write(data); err != nil {
		tmp.Close()
		return err
	}
	if err := tmp.Close(); err != nil {
		return err
	}
	return os.Rename(tmpName, path)
}

// updateUsage mutates one note's ledger record. Failures are dropped on
// purpose: a note that cannot be counted is still a note that works.
func (s *Stores) updateUsage(scope Scope, name string, fn func(*Usage, bool)) {
	store, err := s.store(scope)
	if err != nil || name == "" {
		return
	}
	s.mu.Lock()
	defer s.mu.Unlock()

	path := usagePath(store)
	notes := readUsageFile(path)
	usage, known := notes[name]
	if !known || usage.Created.IsZero() {
		// Seed from the file so a note written before the ledger existed
		// is aged from its real date, not from today.
		if info, statErr := os.Stat(store.Path(name)); statErr == nil {
			usage.Created = info.ModTime().UTC()
		}
	}
	fn(&usage, known)
	notes[name] = usage
	_ = writeUsageFile(path, notes)
}

// RecordRead counts one retrieval of a note, by the agent's `get` or by
// opening it in the dialog. It is the signal ageing runs on. Being listed
// in the session index does not count: every note is listed, so counting
// it would make the signal constant.
func (s *Stores) RecordRead(scope Scope, name string) {
	s.updateUsage(scope, name, func(u *Usage, _ bool) {
		now := s.clock()
		if u.Created.IsZero() {
			u.Created = now
		}
		u.Reads++
		u.LastUsed = now
	})
}

// RecordWrite marks a note as current after a save or replace. Editing a
// note is a stronger signal than reading it: someone chose it.
func (s *Stores) RecordWrite(scope Scope, name string) {
	s.updateUsage(scope, name, func(u *Usage, known bool) {
		now := s.clock()
		if !known || u.Created.IsZero() {
			// A new note starts now on the same clock the read counter
			// uses. Falling back to the file's mtime here would make a
			// just-written note look older than the ledger says.
			u.Created = now
		}
		u.LastWritten = now
	})
}

// dropUsage forgets a note's record, so a name that is saved again later
// does not inherit the old note's history.
func (s *Stores) dropUsage(scope Scope, name string) {
	store, err := s.store(scope)
	if err != nil {
		return
	}
	s.mu.Lock()
	defer s.mu.Unlock()

	path := usagePath(store)
	notes := readUsageFile(path)
	if _, ok := notes[name]; !ok {
		return
	}
	delete(notes, name)
	_ = writeUsageFile(path, notes)
}

// clock is the ageing clock. Tests set it; production reads the wall.
func (s *Stores) clock() time.Time {
	if s.now != nil {
		return s.now()
	}
	return time.Now()
}

// agePolicy fills any unset window from the default, so a caller can
// override one limit without repeating the others.
func (s *Stores) agePolicy() AgePolicy {
	policy := s.policy
	if policy.FadeAfter <= 0 {
		policy.FadeAfter = DefaultAgePolicy.FadeAfter
	}
	if policy.RetireUnusedAfter <= 0 {
		policy.RetireUnusedAfter = DefaultAgePolicy.RetireUnusedAfter
	}
	if policy.RetireUsedAfter <= 0 {
		policy.RetireUsedAfter = DefaultAgePolicy.RetireUsedAfter
	}
	return policy
}

// ageOf places one note on the curve. The retirement limit depends on
// whether the note has ever been read.
func ageOf(usage Usage, policy AgePolicy, now time.Time) NoteAge {
	activity := usage.activity()
	idle := now.Sub(activity)
	if idle < 0 {
		idle = 0
	}
	retireAfter := policy.RetireUsedAfter
	if usage.Reads == 0 {
		retireAfter = policy.RetireUnusedAfter
	}
	state := AgeActive
	switch {
	case idle >= retireAfter:
		state = AgeRetired
	case idle >= policy.FadeAfter:
		state = AgeFading
	}
	return NoteAge{
		State:       state,
		Idle:        idle,
		FadeAfter:   policy.FadeAfter,
		RetireAfter: retireAfter,
		Reads:       usage.Reads,
		LastUsed:    usage.LastUsed,
	}
}

// AgeInfo returns the note's ageing state as List computed it.
func (i Item) AgeInfo() NoteAge {
	return NoteAge{
		State:       i.State,
		Idle:        i.Idle,
		FadeAfter:   i.FadeAfter,
		RetireAfter: i.RetireAfter,
		Reads:       i.Reads,
		LastUsed:    i.LastUsed,
	}
}

// AgeOf reads one note's ageing state, for callers that have a name and
// not an Item. The bool is false when the note does not exist.
func (s *Stores) AgeOf(scope Scope, name string) (NoteAge, bool) {
	store, err := s.store(scope)
	if err != nil {
		return NoteAge{}, false
	}
	entry, _, err := store.Get(name)
	if err != nil {
		return NoteAge{}, false
	}
	usage, ok := s.loadUsage(store)[name]
	if !ok || usage.Created.IsZero() {
		usage.Created = entry.Updated
	}
	return ageOf(usage, s.agePolicy(), s.clock()), true
}

// idleText renders an idle duration the way a person would say it.
func (a NoteAge) idleText() string {
	days := int(a.Idle.Hours() / 24)
	switch {
	case days <= 0:
		return "less than a day"
	case days == 1:
		return "1 day"
	default:
		return fmt.Sprintf("%d days", days)
	}
}

// daysText renders a policy window, rounded up so "3 months" is not
// reported as 89 days.
func daysText(d time.Duration) string {
	days := int((d + 24*time.Hour - 1) / (24 * time.Hour))
	if days == 1 {
		return "1 day"
	}
	return fmt.Sprintf("%d days", days)
}

// Badge is the compact ageing label the dialog puts beside a note.
func (a NoteAge) Badge() string {
	switch a.State {
	case AgeRetired:
		return "retired, " + a.idleText() + " idle"
	case AgeFading:
		return "fading, " + a.idleText() + " idle"
	}
	if a.Reads > 0 {
		noun := "reads"
		if a.Reads == 1 {
			noun = "read"
		}
		return fmt.Sprintf("%d %s, %s ago", a.Reads, noun, a.idleText())
	}
	return "unread, " + a.idleText() + " old"
}

// Explanation is the sentence the dialog shows when a note is opened, so
// decay is never silent: the user can see why a note is fading and what
// would bring it back.
func (a NoteAge) Explanation() string {
	switch a.State {
	case AgeRetired:
		if a.Reads == 0 {
			return fmt.Sprintf("Retired: unused for %s and never read, so it is out of the session prompt. The file is untouched and memory search still finds it; opening it here or reading it with the memory tool revives it.", a.idleText())
		}
		return fmt.Sprintf("Retired: unused for %s since its last read, so it is out of the session prompt. The file is untouched; opening it revives it.", a.idleText())
	case AgeFading:
		return fmt.Sprintf("Fading: unused for %s. It retires from the session prompt at %s idle; opening it resets the clock.", a.idleText(), daysText(a.RetireAfter))
	}
	if a.Reads == 0 {
		return fmt.Sprintf("Not read yet. It fades after %s idle and retires at %s; reading or editing it resets the clock.", daysText(a.FadeAfter), daysText(a.RetireAfter))
	}
	return fmt.Sprintf("Read %d time(s), last %s ago. It is in use, so nothing is ageing.", a.Reads, a.idleText())
}
