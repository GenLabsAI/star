// Package memory is the agent's durable memory over the project knowledge
// store. It answers three questions the knowledge package does not: which
// scope an entry belongs to, what the agent already knows when a session
// starts, and whether a new note says something the store does not.
//
// Storage stays in internal/knowledge: one markdown file per entry, so a
// person can read, diff and commit what the agent learned.
package memory

import (
	"errors"
	"fmt"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"time"
	"unicode"

	"github.com/charmbracelet/crush/internal/config"
	"github.com/charmbracelet/crush/internal/datadir"
	"github.com/charmbracelet/crush/internal/knowledge"
)

// Scope is where an entry lives. Repo entries travel with the repository
// (its data directory); global entries follow the user across every
// repository.
type Scope string

const (
	// ScopeRepo is the default: knowledge about this repository.
	ScopeRepo Scope = "repo"
	// ScopeGlobal is knowledge about the user and their machine, true in
	// every repository they work in.
	ScopeGlobal Scope = "global"
)

// ErrExists is returned by Save when the name is taken and the caller did
// not ask to replace it. The agent is expected to read the existing entry
// and decide to supersede it, rather than write over a better note.
var ErrExists = errors.New("entry already exists; read it first, then save with replace set")

// Item is one memory entry as the tool and the dialog list it.
type Item struct {
	Name    string    `json:"name"`
	Scope   Scope     `json:"scope"`
	Summary string    `json:"summary"`
	Size    int64     `json:"size"`
	Updated time.Time `json:"updated"`
	Path    string    `json:"path"`
	// Reads is how many times the note was opened by the agent or by a
	// person in the dialog. It is the usage signal ageing runs on.
	Reads int `json:"reads"`
	// LastUsed is the last read, zero for a note never opened.
	LastUsed time.Time `json:"last_used"`
	// State is where the note sits on the ageing curve.
	State AgeState `json:"state"`
	// Idle is how long since the note was created, written or read.
	Idle time.Duration `json:"idle"`
	// FadeAfter and RetireAfter are the windows that applied when the
	// item was listed, so the dialog can explain the state without
	// re-deriving the policy.
	FadeAfter   time.Duration `json:"fade_after"`
	RetireAfter time.Duration `json:"retire_after"`
}

// Stores is the pair of knowledge stores an agent reads and writes. Both
// are plain directories, so a missing one is an empty memory.
type Stores struct {
	repo   *knowledge.Store
	global *knowledge.Store

	// policy decides when an idle note fades and retires. The zero value
	// means DefaultAgePolicy.
	policy AgePolicy
	// now is the ageing clock, so tests do not have to sleep.
	now func() time.Time
	// mu serialises ledger writes. Reads tolerate a small race: writes
	// land by rename, so a reader sees the old ledger or the new one.
	mu sync.Mutex

	// allowSecrets disables the credential guard on the write path. It
	// exists only for the evaluation harness, which measures the store
	// before the guard existed; production never sets it.
	allowSecrets bool
}

// NewStores resolves the repo and global stores for a project. dataDir is
// the project's data directory when the config names one; empty falls back
// to the same directory the `star knowledge` command uses.
func NewStores(projectDir, dataDir string) *Stores {
	repoDir := filepath.Join(datadir.Resolve(projectDir), knowledge.DirName)
	if dataDir != "" {
		repoDir = filepath.Join(dataDir, knowledge.DirName)
	}
	// GlobalConfigData returns the global config data file path; the
	// store sits beside it, next to the config it belongs to.
	globalDir := filepath.Join(filepath.Dir(config.GlobalConfigData()), knowledge.DirName)
	return &Stores{
		repo:   knowledge.NewStoreAt(repoDir),
		global: knowledge.NewStoreAt(globalDir),
	}
}

// RepoDir returns the repository store's directory.
func (s *Stores) RepoDir() string { return s.repo.Dir() }

// GlobalDir returns the user store's directory.
func (s *Stores) GlobalDir() string { return s.global.Dir() }

func (s *Stores) store(scope Scope) (*knowledge.Store, error) {
	switch scope {
	case ScopeRepo, "":
		return s.repo, nil
	case ScopeGlobal:
		return s.global, nil
	}
	return nil, fmt.Errorf("Unknown memory scope %q: use %q or %q", scope, ScopeRepo, ScopeGlobal)
}

// Save writes a new entry. An existing name is refused: a note is only
// superseded through Replace, so the newest answer wins on purpose rather
// than by accident.
func (s *Stores) Save(scope Scope, name, body string) (knowledge.Entry, error) {
	return s.write(scope, name, body, false)
}

// Replace overwrites an entry, for a note that is now wrong or thinner.
func (s *Stores) Replace(scope Scope, name, body string) (knowledge.Entry, error) {
	return s.write(scope, name, body, true)
}

func (s *Stores) write(scope Scope, name, body string, replace bool) (knowledge.Entry, error) {
	// Every write path goes through here, the tool and extraction
	// alike, so the credential guard cannot be forgotten by a caller.
	if !s.allowSecrets {
		if kind, found := DetectSecret(body); found {
			return knowledge.Entry{}, &SecretError{Kind: kind}
		}
	}
	store, err := s.store(scope)
	if err != nil {
		return knowledge.Entry{}, err
	}
	if !replace {
		if _, _, err := store.Get(name); err == nil {
			return knowledge.Entry{}, fmt.Errorf("%s: %w", name, ErrExists)
		}
	}
	entry, err := store.Add(name, body)
	if err != nil {
		return knowledge.Entry{}, err
	}
	// A save is the strongest signal a note can have: someone chose it.
	s.RecordWrite(scope, name)
	return entry, nil
}

// Get returns an entry's body from one scope.
func (s *Stores) Get(scope Scope, name string) (knowledge.Entry, string, error) {
	store, err := s.store(scope)
	if err != nil {
		return knowledge.Entry{}, "", err
	}
	return store.Get(name)
}

// Forget deletes an entry from one scope.
func (s *Stores) Forget(scope Scope, name string) error {
	store, err := s.store(scope)
	if err != nil {
		return err
	}
	if err := store.Remove(name); err != nil {
		return err
	}
	s.dropUsage(scope, name)
	return nil
}

// List returns both scopes, repo entries first, newest first inside each
// scope so a fresh capture is easy to find.
func (s *Stores) List() ([]Item, error) {
	var items []Item
	for _, scope := range []Scope{ScopeRepo, ScopeGlobal} {
		store, err := s.store(scope)
		if err != nil {
			return nil, err
		}
		entries, err := store.List()
		if err != nil {
			return nil, err
		}
		ledger := s.loadUsage(store)
		policy := s.agePolicy()
		now := s.clock()
		for _, entry := range entries {
			usage, ok := ledger[entry.Name]
			if !ok || usage.Created.IsZero() {
				usage.Created = entry.Updated
			}
			age := ageOf(usage, policy, now)
			items = append(items, Item{
				Name:        entry.Name,
				Scope:       scope,
				Summary:     entry.Summary,
				Size:        entry.Size,
				Updated:     entry.Updated,
				Path:        entry.Path,
				Reads:       age.Reads,
				LastUsed:    age.LastUsed,
				State:       age.State,
				Idle:        age.Idle,
				FadeAfter:   age.FadeAfter,
				RetireAfter: age.RetireAfter,
			})
		}
	}
	sort.SliceStable(items, func(i, j int) bool {
		if items[i].Scope != items[j].Scope {
			return items[i].Scope == ScopeRepo
		}
		if !items[i].Updated.Equal(items[j].Updated) {
			return items[i].Updated.After(items[j].Updated)
		}
		return items[i].Name < items[j].Name
	})
	return items, nil
}

// Hit is one search result across both scopes.
type Hit struct {
	knowledge.Match
	Scope Scope `json:"scope"`
}

// Search ranks entries in one scope, or in both when scope is empty.
func (s *Stores) Search(query string, scope Scope, limit int) ([]Hit, error) {
	scopes := []Scope{ScopeRepo}
	if scope == "" {
		scopes = []Scope{ScopeRepo, ScopeGlobal}
	} else {
		if _, err := s.store(scope); err != nil {
			return nil, err
		}
		scopes = []Scope{scope}
	}
	var hits []Hit
	for _, sc := range scopes {
		store, err := s.store(sc)
		if err != nil {
			return nil, err
		}
		matches, err := store.Search(query, limit)
		if err != nil {
			return nil, err
		}
		for _, match := range matches {
			hits = append(hits, Hit{Match: match, Scope: sc})
		}
	}
	sort.SliceStable(hits, func(i, j int) bool { return hits[i].Score > hits[j].Score })
	if limit > 0 && len(hits) > limit {
		hits = hits[:limit]
	}
	return hits, nil
}

// Documents returns every entry in one scope with its body.
func (s *Stores) Documents(scope Scope) ([]knowledge.Document, error) {
	store, err := s.store(scope)
	if err != nil {
		return nil, err
	}
	return store.All()
}

// Has reports whether an entry with this name exists in the scope.
func (s *Stores) Has(scope Scope, name string) bool {
	store, err := s.store(scope)
	if err != nil {
		return false
	}
	_, _, err = store.Get(name)
	return err == nil
}

// Index renders the compact list of what is already known, for the start
// of a session. It is deliberately small: names and first lines only, so
// a large store costs a few hundred tokens and the agent calls the memory
// tool for the rest.
//
// It is also where ageing pays for itself. Retired notes are left out, so
// a note nothing reads stops costing a prompt line, and which notes fit
// the entry cap is decided by last use, so the ones that proved useful
// survive. When every note is unused the choice falls back to name, which
// is the stable order a fresh store has.
func (s *Stores) Index(maxEntries int, maxBytes int) string {
	items, err := s.List()
	if err != nil || len(items) == 0 {
		return ""
	}
	active := make([]Item, 0, len(items))
	retired := 0
	for _, item := range items {
		if item.State == AgeRetired {
			retired++
			continue
		}
		active = append(active, item)
	}
	// Choose what fits by use, then render by name. Selection on recency
	// keeps the notes that proved useful when the store outgrows the cap;
	// rendering in name order keeps the block byte-identical when a read
	// does not change the selection, so the provider's prompt cache stays
	// warm. Only a read that swaps a note into the visible set moves it.
	sort.SliceStable(active, func(i, j int) bool {
		if !active[i].LastUsed.Equal(active[j].LastUsed) {
			return active[i].LastUsed.After(active[j].LastUsed)
		}
		if active[i].Scope != active[j].Scope {
			return active[i].Scope == ScopeRepo
		}
		return active[i].Name < active[j].Name
	})
	selected := make([]Item, 0, len(active))
	bytesUsed := 0
	for _, item := range active {
		if maxEntries > 0 && len(selected) >= maxEntries {
			break
		}
		line := fmt.Sprintf("- %s [%s]: %s\n", item.Name, item.Scope, item.Summary)
		if maxBytes > 0 && bytesUsed+len(line) > maxBytes {
			break
		}
		selected = append(selected, item)
		bytesUsed += len(line)
	}
	sort.SliceStable(selected, func(i, j int) bool {
		if selected[i].Scope != selected[j].Scope {
			return selected[i].Scope == ScopeRepo
		}
		return selected[i].Name < selected[j].Name
	})
	var b strings.Builder
	for _, item := range selected {
		fmt.Fprintf(&b, "- %s [%s]: %s\n", item.Name, item.Scope, item.Summary)
	}
	if omitted := len(active) - len(selected); omitted > 0 {
		fmt.Fprintf(&b, "- and %d more\n", omitted)
	}
	// A retired note is invisible in the prompt but not gone, and the
	// agent should know that search still reaches it.
	if retired > 0 {
		hint := fmt.Sprintf("- %d older note(s) retired from this list; memory search still finds them\n", retired)
		if maxBytes <= 0 || b.Len()+len(hint) <= maxBytes {
			b.WriteString(hint)
		}
	}
	return strings.TrimRight(b.String(), "\n")
}

// SimilarThreshold is the measured point at which two bodies count as the
// same note. It is the dedupe gate's one number; artifacts/memory-eval
// records how it was chosen.
const SimilarThreshold = 0.6

// Similar reports whether two bodies say the same thing at the shipped
// threshold.
func Similar(a, b string) bool {
	return SimilarAt(a, b, SimilarThreshold)
}

// SimilarAt reports whether two bodies say the same thing, measured as
// how much of the smaller note's vocabulary the other one shares. It is
// how a fresh capture is dropped instead of stored twice under a
// different name. Containment, not Jaccard: a short note that restates
// the substance of a longer one is still a restatement, and paraphrasing
// loses words.
func SimilarAt(a, b string, threshold float64) bool {
	ta, tb := tokens(a), tokens(b)
	if len(ta) == 0 || len(tb) == 0 {
		return false
	}
	shared := 0
	for token := range ta {
		if tb[token] {
			shared++
		}
	}
	smallest := min(len(ta), len(tb))
	return float64(shared)/float64(smallest) >= threshold
}

// Slug turns a note title into a valid entry name.
func Slug(title string) string {
	var b strings.Builder
	lastDash := false
	for _, r := range strings.ToLower(strings.TrimSpace(title)) {
		switch {
		case r >= 'a' && r <= 'z', r >= '0' && r <= '9':
			b.WriteRune(r)
			lastDash = false
		case r == '.' || r == '_' || r == '-':
			if !lastDash && b.Len() > 0 {
				b.WriteRune(r)
				lastDash = true
			}
		default:
			if !lastDash && b.Len() > 0 {
				b.WriteRune('-')
				lastDash = true
			}
		}
	}
	name := strings.Trim(b.String(), "-._")
	if name == "" {
		return "note"
	}
	if len(name) > 64 {
		name = strings.TrimRight(name[:64], "-._")
	}
	return name
}

// tokens returns the lowercase words of a body that carry meaning, with
// stop words and punctuation dropped so similarity measures content
// rather than phrasing.
func tokens(body string) map[string]bool {
	stop := map[string]bool{
		"the": true, "and": true, "for": true, "with": true, "that": true,
		"this": true, "from": true, "into": true, "not": true, "are": true,
		"was": true, "you": true, "your": true, "when": true, "then": true,
		"use": true, "using": true, "run": true, "will": true, "can": true,
		"has": true, "have": true, "but": true, "its": true, "it's": true,
	}
	out := map[string]bool{}
	for _, field := range strings.FieldsFunc(strings.ToLower(body), func(r rune) bool {
		return !unicode.IsLetter(r) && !unicode.IsDigit(r)
	}) {
		if len(field) < 3 || stop[field] {
			continue
		}
		out[field] = true
	}
	return out
}
