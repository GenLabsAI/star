package memory

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"charm.land/fantasy"
	"github.com/charmbracelet/crush/internal/knowledge"
	"github.com/stretchr/testify/require"
)

// newTestStores returns stores rooted in one temp dir, so a test never
// touches the real repositories or the user's data directory.
func newTestStores(t *testing.T) *Stores {
	t.Helper()
	dir := t.TempDir()
	return &Stores{
		repo:   knowledge.NewStoreAt(filepath.Join(dir, "repo")),
		global: knowledge.NewStoreAt(filepath.Join(dir, "global")),
	}
}

// TestNewStoresPaths pins where each scope lives: the repository's data
// directory, and the user's global data directory.
func TestNewStoresPaths(t *testing.T) {
	home := t.TempDir()
	t.Setenv("XDG_DATA_HOME", filepath.Join(home, "share"))
	t.Setenv("CRUSH_GLOBAL_DATA", "")
	t.Setenv("HOME", home)

	dataDir := filepath.Join(home, "project-data")
	stores := NewStores(filepath.Join(home, "project"), dataDir)

	require.Equal(t, filepath.Join(dataDir, knowledge.DirName), stores.RepoDir())
	require.Equal(t, filepath.Join(home, "share", "crush", knowledge.DirName), stores.GlobalDir())
}

func TestSaveRefusesToClobberWithoutReplace(t *testing.T) {
	t.Parallel()

	stores := newTestStores(t)
	_, err := stores.Save(ScopeRepo, "ci-quirk", "CI runs with -count=1.")
	require.NoError(t, err)

	_, err = stores.Save(ScopeRepo, "ci-quirk", "Something thinner.")
	require.Error(t, err)
	require.ErrorIs(t, err, ErrExists)

	_, body, err := stores.Get(ScopeRepo, "ci-quirk")
	require.NoError(t, err)
	require.Contains(t, body, "-count=1", "the original note must survive a refused save")

	_, err = stores.Replace(ScopeRepo, "ci-quirk", "CI runs with -count=1 because results are cached.")
	require.NoError(t, err)
	_, body, err = stores.Get(ScopeRepo, "ci-quirk")
	require.NoError(t, err)
	require.Contains(t, body, "because results are cached")
}

func TestScopesAreSeparateAndListedTogether(t *testing.T) {
	t.Parallel()

	stores := newTestStores(t)
	_, err := stores.Save(ScopeRepo, "db-port", "This repo uses 5433.")
	require.NoError(t, err)
	_, err = stores.Save(ScopeGlobal, "db-port", "My local Postgres is on 5434.")
	require.NoError(t, err)

	items, err := stores.List()
	require.NoError(t, err)
	require.Len(t, items, 2)
	require.Equal(t, ScopeRepo, items[0].Scope, "repo entries list first")
	require.Equal(t, ScopeGlobal, items[1].Scope)

	_, body, err := stores.Get(ScopeGlobal, "db-port")
	require.NoError(t, err)
	require.Contains(t, body, "5434")
}

func TestSearchRanksNameHitsAboveBodyHits(t *testing.T) {
	t.Parallel()

	stores := newTestStores(t)
	_, err := stores.Save(ScopeRepo, "bench", "Run go test with -benchtime because the suite is slow.")
	require.NoError(t, err)
	_, err = stores.Save(ScopeRepo, "coverage", "Coverage needs -coverprofile on go test.")
	require.NoError(t, err)

	hits, err := stores.Search("go test", ScopeRepo, 5)
	require.NoError(t, err)
	require.Len(t, hits, 2)
	require.Equal(t, "bench", hits[0].Name, "a name hit outranks a body-only hit")

	hits, err = stores.Search("coverprofile", ScopeRepo, 5)
	require.NoError(t, err)
	require.Len(t, hits, 1)
	require.Equal(t, "coverage", hits[0].Name)
	require.Contains(t, hits[0].Excerpt, "coverprofile")
}

func TestSearchEveryTermMustMatch(t *testing.T) {
	t.Parallel()

	stores := newTestStores(t)
	_, err := stores.Save(ScopeRepo, "db", "Postgres listens on 5433.")
	require.NoError(t, err)

	hits, err := stores.Search("postgres mysql", ScopeRepo, 5)
	require.NoError(t, err)
	require.Empty(t, hits, "a two-word query narrows instead of widening")
}

func TestIndexIsCompactAndBounded(t *testing.T) {
	t.Parallel()

	stores := newTestStores(t)
	// Distinct write times, oldest first, so the newest-first order is not
	// decided by whichever file happened to land a millisecond later.
	for i, name := range []string{"alpha", "beta", "gamma"} {
		_, err := stores.Save(ScopeRepo, name, "# "+name+" headline\n\nbody")
		require.NoError(t, err)
		stamp := time.Now().Add(time.Duration(i-3) * time.Hour)
		require.NoError(t, os.Chtimes(stores.repo.Path(name), stamp, stamp))
	}

	index := stores.Index(2, 1<<20)
	require.Contains(t, index, "gamma", "the newest note is listed first")
	require.Contains(t, index, "beta")
	require.NotContains(t, index, "alpha", "the oldest note is the one that falls off")
	require.Contains(t, index, "and 1 more")

	require.LessOrEqual(t, len(stores.Index(10, 40)), 40+len("\n- and 3 more"))
}

func TestIndexOfAnEmptyStoreIsEmpty(t *testing.T) {
	t.Parallel()

	require.Empty(t, newTestStores(t).Index(10, 1000))
}

func TestSimilarFindsRestatements(t *testing.T) {
	t.Parallel()

	same := Similar(
		"CI runs go test with -count=1 so cached results are not used.",
		"Go test in CI needs -count=1, cached results hide failures.",
	)
	require.True(t, same)

	different := Similar(
		"CI runs go test with -count=1 so cached results are not used.",
		"Postgres listens on 5433 because 5432 is taken by the container.",
	)
	require.False(t, different)
}

func TestSlug(t *testing.T) {
	t.Parallel()

	require.Equal(t, "ci-runs-tests", Slug("CI runs tests!"))
	require.Equal(t, "db.port", Slug("db.port"))
	require.Equal(t, "note", Slug("   "))
	require.LessOrEqual(t, len(Slug(strings.Repeat("a", 200))), 64)
}

func runTool(t *testing.T, stores *Stores, params ToolParams) fantasy.ToolResponse {
	t.Helper()
	input, err := json.Marshal(params)
	require.NoError(t, err)
	resp, err := NewTool(stores).Run(context.Background(), fantasy.ToolCall{Name: ToolName, Input: string(input)})
	require.NoError(t, err)
	return resp
}

func TestToolSaveThenGetAndForget(t *testing.T) {
	t.Parallel()

	stores := newTestStores(t)
	body := "# DB port\n\nLocal Postgres listens on 5433 because 5432 is taken."

	saved := runTool(t, stores, ToolParams{Action: "save", Name: "db-port", Body: body})
	require.False(t, saved.IsError, saved.Content)
	require.Contains(t, saved.Content, "Saved repo note")

	again := runTool(t, stores, ToolParams{Action: "save", Name: "db-port", Body: "thin"})
	require.True(t, again.IsError, "an existing name is refused without replace")
	require.Contains(t, again.Content, "already exists")
	require.Contains(t, again.Content, "5433", "the refusal shows what is already stored")

	// The refusal points at the fix: read, then replace.
	replaced := runTool(t, stores, ToolParams{Action: "save", Name: "db-port", Body: body + "\n\nMoved after the container upgrade.", Replace: true})
	require.False(t, replaced.IsError, replaced.Content)

	got := runTool(t, stores, ToolParams{Action: "get", Name: "db-port"})
	require.False(t, got.IsError)
	require.Contains(t, got.Content, "container upgrade")

	search := runTool(t, stores, ToolParams{Action: "search", Query: "postgres"})
	require.Contains(t, search.Content, "db-port")

	forgotten := runTool(t, stores, ToolParams{Action: "forget", Name: "db-port"})
	require.Contains(t, forgotten.Content, "Forgot")
	require.False(t, stores.Has(ScopeRepo, "db-port"))
}

func TestToolRejectsBadInput(t *testing.T) {
	t.Parallel()

	stores := newTestStores(t)

	require.True(t, runTool(t, stores, ToolParams{Action: "save", Name: "", Body: "x"}).IsError)
	require.True(t, runTool(t, stores, ToolParams{Action: "save", Name: "x", Body: " "}).IsError)
	require.True(t, runTool(t, stores, ToolParams{Action: "nope"}).IsError)
	require.True(t, runTool(t, stores, ToolParams{Action: "", Name: "x"}).IsError)
	require.True(t, runTool(t, stores, ToolParams{Action: "save", Name: "x", Body: "y", Scope: "galaxy"}).IsError)
}

func TestToolGetFindsNoteInTheOtherScope(t *testing.T) {
	t.Parallel()

	stores := newTestStores(t)
	_, err := stores.Save(ScopeGlobal, "style", "Prefers table tests.")
	require.NoError(t, err)

	got := runTool(t, stores, ToolParams{Action: "get", Name: "style"})
	require.False(t, got.IsError)
	require.Contains(t, got.Content, "Prefers table tests")
	require.Contains(t, got.Content, "[global]")
}
