package memory

import (
	"context"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
)

// TestResolveConflict pins the one rule: the newer note wins, equal times
// go to the account copy, and a copy with no time loses to one with a time.
func TestResolveConflict(t *testing.T) {
	t.Parallel()

	earlier := time.Date(2026, 12, 20, 9, 0, 0, 0, time.UTC)
	later := earlier.Add(time.Minute)

	got := ResolveConflict(
		Revision{Body: "new lockfile", UpdatedAt: later},
		Revision{Body: "old lockfile", UpdatedAt: earlier},
	)
	require.Equal(t, "local", got.WinnerSide)
	require.Equal(t, "new lockfile", got.Winner.Body)
	require.Equal(t, "old lockfile", got.Loser.Body)

	got = ResolveConflict(
		Revision{Body: "local", UpdatedAt: earlier},
		Revision{Body: "account", UpdatedAt: later},
	)
	require.Equal(t, "account", got.WinnerSide)
	require.Equal(t, "account", got.Winner.Body)

	got = ResolveConflict(
		Revision{Body: "local", UpdatedAt: earlier},
		Revision{Body: "account", UpdatedAt: earlier},
	)
	require.Equal(t, "account", got.WinnerSide, "a tie goes to the shared account copy")

	got = ResolveConflict(
		Revision{Body: "local"},
		Revision{Body: "account", UpdatedAt: earlier},
	)
	require.Equal(t, "account", got.WinnerSide, "an untimed copy loses")

	// Superseded names stay valid entry names at every length.
	name := SupersededName(strings.Repeat("a", 64), earlier)
	require.LessOrEqual(t, len(name), 64)
	require.True(t, Superseded(name))
	require.NotEmpty(t, SupersededBody("db-port", later, "old"))
}

// TestNewerAnswerServedAndOlderKeptSuperseded is the whole conflict rule
// end to end: one writer adds a note, a second writer adds a contradicting
// note for the same entry, and a reader is served the newer answer while
// the older one is still visible, marked superseded.
func TestNewerAnswerServedAndOlderKeptSuperseded(t *testing.T) {
	fake := newFakeMemoryServer(t, "tok")
	project := "github.com/genlabsai/star"
	deviceA := newSyncedStores(t, fake, project)
	deviceB := newSyncedStores(t, fake, project)

	// Writer one adds the note.
	_, err := deviceA.Save(ScopeRepo, "db-port", "Postgres listens on 5433.")
	require.NoError(t, err)

	// Writer two, later, adds the contradicting note for the same entry.
	time.Sleep(20 * time.Millisecond)
	_, err = deviceB.Replace(ScopeRepo, "db-port", "Postgres listens on 5434.")
	require.NoError(t, err)
	require.Contains(t, fake.get("repo", project, "db-port").Body, "5434")

	// Reader one syncs and reads: the newer answer wins.
	result := deviceA.Sync(context.Background())
	require.Zero(t, result.Conflicts, "a decided conflict is not left open")
	_, body, err := deviceA.Get(ScopeRepo, "db-port")
	require.NoError(t, err)
	require.Contains(t, body, "5434", "the reader is served the newer answer")
	require.NotContains(t, body, "5433")

	// The older note is still there, visible and marked superseded.
	items, err := deviceA.List()
	require.NoError(t, err)
	var current, superseded *Item
	for i := range items {
		switch {
		case items[i].Name == "db-port":
			current = &items[i]
		case items[i].Superseded:
			superseded = &items[i]
		}
	}
	require.NotNil(t, current)
	require.False(t, current.Superseded)
	require.NotNil(t, superseded, "the old note is kept and marked superseded")
	require.True(t, Superseded(superseded.Name))
	_, oldBody, err := deviceA.Get(ScopeRepo, superseded.Name)
	require.NoError(t, err)
	require.Contains(t, oldBody, "5433", "the old note's text is kept, not lost")
	require.Contains(t, oldBody, "Superseded by `db-port`")
	require.Contains(t, superseded.Summary, "Superseded by")

	// The superseded copy is history, not an answer: the session index and
	// search leave it out.
	index := deviceA.Index(16, 1<<20)
	require.Contains(t, index, "db-port [repo]: Postgres listens on 5434.")
	require.NotContains(t, index, "5433")
	require.NotContains(t, index, SupersededTag)

	hits, err := deviceA.Search("5433", "", 8)
	require.NoError(t, err)
	require.Empty(t, hits, "search never serves a superseded answer")
	hits, err = deviceA.Search("postgres", "", 8)
	require.NoError(t, err)
	require.Len(t, hits, 1)
	require.Equal(t, "db-port", hits[0].Name)

	// The account keeps both too: the winner is the note and the old body
	// is its own marked note.
	account := fake.get("repo", project, "db-port")
	require.NotNil(t, account)
	require.Contains(t, account.Body, "5434")
	verify := newSyncedStores(t, fake, project)
	verify.Sync(context.Background())
	items, err = verify.List()
	require.NoError(t, err)
	require.Len(t, items, 2, "a fresh machine sees the note and its superseded copy")
}

// TestAccountNewerWinsOnCollision covers the other side of the rule: a
// local save whose write time is older than the account copy loses, and
// its own text is kept marked superseded.
func TestAccountNewerWinsOnCollision(t *testing.T) {
	fake := newFakeMemoryServer(t, "tok")
	project := "github.com/genlabsai/star"
	fake.mu.Lock()
	fake.notes[fake.key("repo", project, "db-port")] = &fakeNote{
		Name: "db-port", Scope: "repo", ProjectKey: project,
		Body: "Postgres listens on 5434.", Version: 4,
		UpdatedAt: time.Now().UTC().Add(time.Minute),
	}
	fake.mu.Unlock()
	stores := newSyncedStores(t, fake, project)

	_, err := stores.Save(ScopeRepo, "db-port", "Postgres listens on 5433.")
	require.NoError(t, err)

	_, body, err := stores.Get(ScopeRepo, "db-port")
	require.NoError(t, err)
	require.Contains(t, body, "5434", "the newer account answer wins")

	items, err := stores.List()
	require.NoError(t, err)
	require.Len(t, items, 2)
	var supersededName string
	for _, item := range items {
		if item.Name == "db-port" {
			require.False(t, item.Superseded)
		}
		if item.Superseded {
			supersededName = item.Name
		}
	}
	require.NotEmpty(t, supersededName)
	_, oldBody, err := stores.Get(ScopeRepo, supersededName)
	require.NoError(t, err)
	require.Contains(t, oldBody, "5433")
	require.Contains(t, oldBody, "Superseded by `db-port`")
}

// TestLocalReplaceKeepsOldBodySuperseded covers a plain local correction
// while signed out: the old note stays as a marked entry.
func TestLocalReplaceKeepsOldBodySuperseded(t *testing.T) {
	t.Parallel()

	stores := newTestStores(t)
	_, err := stores.Save(ScopeRepo, "db-port", "Postgres listens on 5433.")
	require.NoError(t, err)
	_, err = stores.Replace(ScopeRepo, "db-port", "Postgres listens on 5434.")
	require.NoError(t, err)

	_, body, err := stores.Get(ScopeRepo, "db-port")
	require.NoError(t, err)
	require.Contains(t, body, "5434")

	items, err := stores.List()
	require.NoError(t, err)
	require.Len(t, items, 2)
	var supersededName string
	for _, item := range items {
		if item.Superseded {
			supersededName = item.Name
		}
	}
	require.True(t, Superseded(supersededName))
	_, oldBody, err := stores.Get(ScopeRepo, supersededName)
	require.NoError(t, err)
	require.Contains(t, oldBody, "5433")
	require.Contains(t, oldBody, "Superseded by `db-port`")
	require.NotContains(t, stores.Index(16, 1<<20), "5433")
}
