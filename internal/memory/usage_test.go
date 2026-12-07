package memory

import (
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
)

// clockAt makes a store's ageing clock controllable, so these tests move
// months in a millisecond instead of sleeping.
func clockAt(stores *Stores, at time.Time) *time.Time {
	now := at
	stores.now = func() time.Time { return now }
	return &now
}

func requireState(t *testing.T, stores *Stores, name string, want AgeState) Item {
	t.Helper()
	items, err := stores.List()
	require.NoError(t, err)
	for _, item := range items {
		if item.Name == name {
			require.Equal(t, want, item.State, "%s should be %s", name, want)
			return item
		}
	}
	require.Failf(t, "note not listed", "%s is missing from List", name)
	return Item{}
}

// TestOneQuietWeekDoesNotAgeANote pins the requirement that made the
// windows long: a note that is not read for a week is not decaying.
func TestOneQuietWeekDoesNotAgeANote(t *testing.T) {
	t.Parallel()

	stores := newTestStores(t)
	now := clockAt(stores, time.Date(2026, 6, 1, 12, 0, 0, 0, time.UTC))

	_, err := stores.Save(ScopeRepo, "cgo-traps", "# CGO\n\nThe build box has no C compiler.")
	require.NoError(t, err)

	*now = now.Add(7 * 24 * time.Hour)
	item := requireState(t, stores, "cgo-traps", AgeActive)
	require.Equal(t, 7*24*time.Hour, item.Idle)
	require.Zero(t, item.Reads)
	require.Contains(t, stores.Index(16, 2500), "cgo-traps", "a quiet week keeps the note in the prompt")
}

// TestAgeingFadesThenRetiresAnUnusedNote walks the whole curve and checks
// that retirement is visible, explained, and reversible.
func TestAgeingFadesThenRetiresAnUnusedNote(t *testing.T) {
	t.Parallel()

	stores := newTestStores(t)
	now := clockAt(stores, time.Date(2026, 6, 1, 12, 0, 0, 0, time.UTC))
	_, err := stores.Save(ScopeRepo, "cgo-traps", "# CGO\n\nThe build box has no C compiler.")
	require.NoError(t, err)

	*now = now.Add(31 * 24 * time.Hour)
	item := requireState(t, stores, "cgo-traps", AgeFading)
	require.Contains(t, item.AgeInfo().Badge(), "fading")
	require.Contains(t, item.AgeInfo().Explanation(), "31 days")
	require.Contains(t, stores.Index(16, 2500), "cgo-traps", "a fading note still costs one prompt line")

	*now = now.Add(60 * 24 * time.Hour) // 91 days idle
	item = requireState(t, stores, "cgo-traps", AgeRetired)
	require.Contains(t, item.AgeInfo().Badge(), "retired")
	require.Contains(t, item.AgeInfo().Explanation(), "never read")
	index := stores.Index(16, 2500)
	require.NotContains(t, index, "- cgo-traps", "a retired note stops costing a prompt line")
	require.Contains(t, index, "retired from this list", "the prompt says the note still exists")

	// Nothing was deleted: the file is still there, still readable.
	_, body, err := stores.Get(ScopeRepo, "cgo-traps")
	require.NoError(t, err)
	require.Contains(t, body, "no C compiler")
}

// TestReadingRevivesARetiredNote is the other half of the model: use is
// what keeps a note, and a retired note is one read away from returning.
func TestReadingRevivesARetiredNote(t *testing.T) {
	t.Parallel()

	stores := newTestStores(t)
	now := clockAt(stores, time.Date(2026, 6, 1, 12, 0, 0, 0, time.UTC))
	_, err := stores.Save(ScopeRepo, "cgo-traps", "The build box has no C compiler.")
	require.NoError(t, err)

	*now = now.Add(120 * 24 * time.Hour)
	requireState(t, stores, "cgo-traps", AgeRetired)

	stores.RecordRead(ScopeRepo, "cgo-traps")
	item := requireState(t, stores, "cgo-traps", AgeActive)
	require.Equal(t, 1, item.Reads)
	require.Zero(t, item.Idle)
	require.Contains(t, stores.Index(16, 2500), "cgo-traps")
}

// TestUsedNotesGetALongerWindow pins the asymmetry the policy explains:
// a note that has been read once retires later than one nobody opened.
func TestUsedNotesGetALongerWindow(t *testing.T) {
	t.Parallel()

	stores := newTestStores(t)
	now := clockAt(stores, time.Date(2026, 6, 1, 12, 0, 0, 0, time.UTC))
	_, err := stores.Save(ScopeRepo, "never-read", "A guess nobody checked.")
	require.NoError(t, err)
	_, err = stores.Save(ScopeRepo, "read-once", "A trap someone hit and wrote down.")
	require.NoError(t, err)
	stores.RecordRead(ScopeRepo, "read-once")

	*now = now.Add(100 * 24 * time.Hour)
	requireState(t, stores, "never-read", AgeRetired)
	requireState(t, stores, "read-once", AgeFading)

	*now = now.Add(85 * 24 * time.Hour) // 185 days since the read
	requireState(t, stores, "read-once", AgeRetired)
}

// TestIndexPutsUsedNotesFirst protects the entry cap: when a store is
// larger than the prompt budget, the notes that proved useful keep their
// place and unused ones fall off first.
func TestIndexPutsUsedNotesFirst(t *testing.T) {
	t.Parallel()

	stores := newTestStores(t)
	now := clockAt(stores, time.Date(2026, 6, 1, 12, 0, 0, 0, time.UTC))
	for _, name := range []string{"alpha", "beta", "zeta"} {
		_, err := stores.Save(ScopeRepo, name, "# "+name+"\n\nbody")
		require.NoError(t, err)
	}
	*now = now.Add(24 * time.Hour)
	stores.RecordRead(ScopeRepo, "zeta")

	index := stores.Index(2, 1<<20)
	require.Contains(t, index, "zeta")
	require.Contains(t, index, "alpha")
	require.NotContains(t, index, "beta", "an unused note falls off before a used one")
	require.Contains(t, index, "and 1 more")
}

// TestLegacyNotesAgeFromTheirFileDate makes the upgrade harmless: a note
// written before the ledger existed is aged from its modification time,
// not from the day this feature shipped.
func TestLegacyNotesAgeFromTheirFileDate(t *testing.T) {
	t.Parallel()

	stores := newTestStores(t)
	now := clockAt(stores, time.Date(2026, 6, 1, 12, 0, 0, 0, time.UTC))
	_, err := stores.repo.Add("old-note", "# Old\n\nWritten before usage counting existed.")
	require.NoError(t, err)
	old := now.Add(-100 * 24 * time.Hour)
	require.NoError(t, os.Chtimes(stores.repo.Path("old-note"), old, old))

	item := requireState(t, stores, "old-note", AgeRetired)
	require.Zero(t, item.Reads)
	require.GreaterOrEqual(t, item.Idle, 99*24*time.Hour)
}

// TestLedgerIsNotANote keeps the sidecar invisible to every reader of the
// knowledge store, including the unchanged `star knowledge` command.
func TestLedgerIsNotANote(t *testing.T) {
	t.Parallel()

	stores := newTestStores(t)
	_, err := stores.Save(ScopeRepo, "db-port", "Local Postgres is on 5433.")
	require.NoError(t, err)
	stores.RecordRead(ScopeRepo, "db-port")

	items, err := stores.List()
	require.NoError(t, err)
	require.Len(t, items, 1, "the usage ledger must not appear as an entry")

	info, err := os.Stat(filepath.Join(stores.RepoDir(), usageFileName))
	require.NoError(t, err)
	require.Positive(t, info.Size())
	_, err = os.Stat(filepath.Join(stores.RepoDir(), "db-port.md"))
	require.NoError(t, err, "the note is still a plain markdown file")
}

// TestForgetClearsUsage stops a reused name from inheriting a dead note's
// history.
func TestForgetClearsUsage(t *testing.T) {
	t.Parallel()

	stores := newTestStores(t)
	_, err := stores.Save(ScopeRepo, "ci", "CI needs -count=1.")
	require.NoError(t, err)
	stores.RecordRead(ScopeRepo, "ci")
	require.NoError(t, stores.Forget(ScopeRepo, "ci"))

	_, err = stores.Save(ScopeRepo, "ci", "CI needs -count=1 and a cold cache.")
	require.NoError(t, err)
	item := requireState(t, stores, "ci", AgeActive)
	require.Zero(t, item.Reads)
	require.True(t, item.LastUsed.IsZero())
}

// TestToolGetCountsAsAReadButSearchDoesNot pins what the usage signal
// means: opening a note is a read, and a search hit is not, because a
// search can expose every note on a subject without anyone reading one.
func TestToolGetCountsAsAReadButSearchDoesNot(t *testing.T) {
	t.Parallel()

	stores := newTestStores(t)
	_, err := stores.Save(ScopeRepo, "db-port", "Local Postgres is on 5433.")
	require.NoError(t, err)
	_, err = stores.Save(ScopeRepo, "ci", "CI needs -count=1.")
	require.NoError(t, err)

	require.False(t, runTool(t, stores, ToolParams{Action: "get", Name: "db-port"}).IsError)
	age, ok := stores.AgeOf(ScopeRepo, "db-port")
	require.True(t, ok)
	require.Equal(t, 1, age.Reads)

	require.False(t, runTool(t, stores, ToolParams{Action: "search", Query: "ci"}).IsError)
	age, ok = stores.AgeOf(ScopeRepo, "ci")
	require.True(t, ok)
	require.Zero(t, age.Reads, "a search hit is an exposure, not a read")
}

// TestAgePolicyIsGentle guards the numbers the dialog promises. Shrinking
// these would silently throw away knowledge after a holiday.
func TestAgePolicyIsGentle(t *testing.T) {
	t.Parallel()

	require.GreaterOrEqual(t, DefaultAgePolicy.FadeAfter, 14*24*time.Hour)
	require.GreaterOrEqual(t, DefaultAgePolicy.RetireUnusedAfter, 60*24*time.Hour)
	require.Greater(t, DefaultAgePolicy.RetireUsedAfter, DefaultAgePolicy.RetireUnusedAfter)
}
