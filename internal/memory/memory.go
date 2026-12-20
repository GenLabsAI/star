// Package memory is the agent's durable memory over the project knowledge
// store. It answers three questions the knowledge package does not: which
// scope an entry belongs to, what the agent already knows when a session
// starts, and whether a new note says something the store does not.
//
// Storage stays in internal/knowledge: one markdown file per entry, so a
// person can read, diff and commit what the agent learned.
package memory

import (
	"context"
	"errors"
	"fmt"
	"path/filepath"
	"sort"
	"strings"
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

// Item is one memory entry as the tool and the dialog list it. A note has
// no age or usage state: it stays exactly as written until someone edits,
// replaces or forgets it.
type Item struct {
	Name    string    `json:"name"`
	Scope   Scope     `json:"scope"`
	Summary string    `json:"summary"`
	Size    int64     `json:"size"`
	Updated time.Time `json:"updated"`
	Path    string    `json:"path"`
	// Superseded is true when this entry keeps an older version of a
	// note that lost a conflict. It is listed, never served as the note.
	Superseded bool `json:"superseded,omitempty"`
}

// Stores is the pair of knowledge stores an agent reads and writes. Both
// are plain directories, so a missing one is an empty memory.
type Stores struct {
	repo   *knowledge.Store
	global *knowledge.Store

	// allowSecrets disables the credential guard on the write path. It
	// exists only for the evaluation harness, which measures the store
	// before the guard existed; production never sets it.
	allowSecrets bool

	// identity is resolved once for the workspace, and syncer pushes and
	// pulls the account copy when signed in with a git remote.
	identity Identity
	syncer   *Syncer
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
	stores := &Stores{
		repo:   knowledge.NewStoreAt(repoDir),
		global: knowledge.NewStoreAt(globalDir),
	}
	stores.identity = ResolveIdentity(projectDir)
	if stores.identity.SignedIn && !stores.identity.MachineOnly {
		remote := NewRemoteClient(stores.identity.APIBase, stores.identity.Token)
		statePath := filepath.Join(filepath.Dir(repoDir), "memory-sync.json")
		stores.syncer = newSyncer(stores, stores.identity, remote, statePath)
	}
	return stores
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
	var (
		oldBody    string
		oldUpdated time.Time
		hadOld     bool
	)
	if existing, got, getErr := store.Get(name); getErr == nil {
		hadOld, oldBody, oldUpdated = true, got, existing.Updated
		if !replace {
			return knowledge.Entry{}, fmt.Errorf("%s: %w", name, ErrExists)
		}
	}
	entry, err := store.Add(name, body)
	if err != nil {
		return knowledge.Entry{}, err
	}
	// A replace is the newer version by definition, so the older body is
	// kept marked superseded instead of vanishing.
	if replace && hadOld && strings.TrimRight(oldBody, "\n") != strings.TrimRight(body, "\n") {
		if oldUpdated.IsZero() {
			oldUpdated = entry.Updated
		}
		s.supersede(scope, name, entry.Updated, oldUpdated, oldBody)
	}
	if s.syncer != nil {
		stored := body
		if _, got, getErr := store.Get(name); getErr == nil {
			stored = got
		}
		s.syncer.afterWrite(scope, name, stored, replace)
	}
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
	if s.syncer != nil {
		s.syncer.afterForget(scope, name)
	}
	return nil
}

// Identity returns the resolved account and project identity.
func (s *Stores) Identity() Identity { return s.identity }

// Sync runs the account sync pass at startup: upload notes that are only
// on disk the first time, refresh the cache, and retry queued writes.
// Signed out or without a remote it is a no-op.
func (s *Stores) Sync(ctx context.Context) SyncResult {
	if s.syncer == nil {
		return SyncResult{MachineKey: s.identity.MachineOnly}
	}
	return s.syncer.Sync(ctx)
}

// AccountStatus describes where this workspace's memory lives for the
// /memory dialog. It never does network I/O.
func (s *Stores) AccountStatus() string {
	if s.identity.MachineOnly {
		return "This folder has no git remote, so memory stays on this machine only."
	}
	if !s.identity.SignedIn {
		return "Signed out: memory stays on this machine only. Run `star login` to sync it to your account."
	}
	if s.syncer != nil {
		return s.syncer.Status()
	}
	return "Synced with " + s.identity.ProjectKey + "."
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
		for _, entry := range entries {
			items = append(items, Item{
				Name:       entry.Name,
				Scope:      scope,
				Summary:    entry.Summary,
				Size:       entry.Size,
				Updated:    entry.Updated,
				Path:       entry.Path,
				Superseded: Superseded(entry.Name),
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
	var scopes []Scope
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
			// A superseded version is history, not an answer.
			if Superseded(match.Name) {
				continue
			}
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
// The order is the listing order: repo first, newest first. Nothing about
// a read changes it, so the block stays byte-identical between sessions
// and the provider's prompt cache stays warm.
func (s *Stores) Index(maxEntries int, maxBytes int) string {
	items, err := s.List()
	if err != nil || len(items) == 0 {
		return ""
	}
	var b strings.Builder
	bytesUsed := 0
	listed := 0
	current := make([]Item, 0, len(items))
	for _, item := range items {
		if item.Superseded {
			continue
		}
		current = append(current, item)
	}
	items = current
	for _, item := range items {
		if maxEntries > 0 && listed >= maxEntries {
			break
		}
		line := fmt.Sprintf("- %s [%s]: %s\n", item.Name, item.Scope, item.Summary)
		if maxBytes > 0 && bytesUsed+len(line) > maxBytes {
			break
		}
		b.WriteString(line)
		bytesUsed += len(line)
		listed++
	}
	if omitted := len(items) - listed; omitted > 0 {
		fmt.Fprintf(&b, "- and %d more\n", omitted)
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
