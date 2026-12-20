package memory

import (
	"fmt"
	"strconv"
	"strings"
	"time"
)

// SupersededTag marks an entry that holds the losing, older version of a
// note. It sits in the entry name (<name>--superseded-<unix>) so the
// marker travels with the note to the account and to every machine
// without any schema change, and a person reading the store sees what
// happened.
const SupersededTag = "--superseded-"

// Revision is one written version of a note: its body and the time it
// was written.
type Revision struct {
	Body      string
	UpdatedAt time.Time
}

// Resolution is the outcome of comparing two versions of one note. The
// loser is returned so the caller can keep it marked superseded.
type Resolution struct {
	Winner     Revision
	Loser      Revision
	WinnerSide string
}

// ResolveConflict is the one rule for two notes that disagree: the newer
// write wins. On equal times the account copy wins, because the account
// is the shared record, and a copy with no time loses to one that has a
// time.
func ResolveConflict(local, account Revision) Resolution {
	if local.UpdatedAt.After(account.UpdatedAt) {
		return Resolution{Winner: local, Loser: account, WinnerSide: "local"}
	}
	return Resolution{Winner: account, Loser: local, WinnerSide: "account"}
}

// Superseded reports whether an entry name holds a superseded version.
func Superseded(name string) bool {
	return strings.Contains(name, SupersededTag)
}

// SupersededName derives the entry name that keeps an older version of
// name written at loserAt. The result is always a valid entry name.
func SupersededName(name string, loserAt time.Time) string {
	suffix := SupersededTag + strconv.FormatInt(loserAt.UTC().Unix(), 10)
	base := name
	if len(base)+len(suffix) > 64 {
		base = strings.TrimRight(base[:64-len(suffix)], "-._")
	}
	if base == "" {
		base = "note"
	}
	return base + suffix
}

// SupersededBody is the marked body of a superseded note: the old text
// is kept whole, under a first line that says who replaced it and when.
func SupersededBody(winner string, winnerAt time.Time, loserBody string) string {
	return fmt.Sprintf("> Superseded by `%s` on %s. This older version is kept for history only.\n\n%s",
		winner, winnerAt.UTC().Format(time.RFC3339), strings.TrimRight(loserBody, "\n"))
}

// storedSuperseded writes the losing version as its own marked entry in
// the scope's store and returns its name and body. It does not touch the
// account. An existing superseded entry with the same body is reused; a
// name collision with a different body gets a numeric suffix, so two
// different old versions written in the same second are both kept.
func (s *Stores) storedSuperseded(scope Scope, name string, winnerAt, loserAt time.Time, loserBody string) (string, string, error) {
	store, err := s.store(scope)
	if err != nil {
		return "", "", err
	}
	if winnerAt.IsZero() {
		winnerAt = loserAt
	}
	marked := SupersededBody(name, winnerAt, loserBody)
	// The same old text already kept for this note is reused, so a second
	// path that decides the same conflict does not store it twice.
	older := strings.TrimRight(loserBody, "\n")
	if docs, err := store.All(); err == nil {
		prefix := "> Superseded by `" + name + "`"
		for _, doc := range docs {
			if !Superseded(doc.Name) || !strings.HasPrefix(doc.Body, prefix) {
				continue
			}
			if strings.HasSuffix(strings.TrimRight(doc.Body, "\n"), older) {
				return doc.Name, doc.Body, nil
			}
		}
	}
	base := SupersededName(name, loserAt)
	for i := 1; i < 100; i++ {
		candidate := base
		if i > 1 {
			tail := "-" + strconv.Itoa(i)
			candidate = base[:min(len(base), 64-len(tail))] + tail
		}
		_, existing, getErr := store.Get(candidate)
		if getErr != nil {
			if _, err := store.Add(candidate, marked); err != nil {
				return "", "", err
			}
			return candidate, marked, nil
		}
		if strings.TrimRight(existing, "\n") == strings.TrimRight(marked, "\n") {
			return candidate, marked, nil
		}
	}
	return "", "", fmt.Errorf("Too many superseded copies of %q at the same time", name)
}

// supersede keeps a losing version locally and, when signed in, creates
// it on the account too.
func (s *Stores) supersede(scope Scope, name string, winnerAt, loserAt time.Time, loserBody string) {
	supName, marked, err := s.storedSuperseded(scope, name, winnerAt, loserAt, loserBody)
	if err != nil {
		return
	}
	if s.syncer != nil {
		s.syncer.pushSuperseded(scope, supName, marked)
	}
}
