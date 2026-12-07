package handoff

// Regression tests for the parts of R2-R7 that need symbols the pre-fix
// commit does not have: the named refusals, the manifest's captured status,
// and the apply-window test seam. Each one asserts the new invariant; the
// old behaviour is covered by rough_edges_behaviour_test.go wherever the old
// API could express it.

import (
	"bytes"
	"context"
	"os"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/require"
)

// TestSideWorktreeRefusalIsNamed pins the two refusals R2 introduces, so the
// UI and the log can tell a foreign directory from an unreconciled one.
func TestSideWorktreeRefusalIsNamed(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	f := newFixture(t)

	dir := filepath.Join(f.src, ".crush", "handoffs", sanitizeSegment("sess-foreign"), sanitizeSegment("ho_foreign"))
	writeFile(t, dir, "user-data.txt", "not a worktree\n", 0o644)
	_, err := AddSideWorktree(ctx, f.src, "sess-foreign", "ho_foreign", f.base)
	require.ErrorIs(t, err, ErrSideWorktreeNotOwned)

	side, err := AddSideWorktree(ctx, f.src, "sess-side", "ho_side", f.base)
	require.NoError(t, err)
	writeFile(t, side, "reconcile-note.txt", "keep me\n", 0o644)
	_, err = AddSideWorktree(ctx, f.src, "sess-side", "ho_side", f.base)
	require.ErrorIs(t, err, ErrSideWorktreeDirty)
}

// TestCreateRecordsTheTreesStatus is R5's other half: the manifest carries
// the porcelain of the tree it describes, captured with the bundle rather
// than read again by the publish.
func TestCreateRecordsTheTreesStatus(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	f := newFixture(t)

	var bundle bytes.Buffer
	m, err := Create(ctx, f.src, &bundle, Options{})
	require.NoError(t, err)
	require.NotEmpty(t, m.Status)
	require.Equal(t,
		gitT(t, f.src, "status", "--porcelain=v1", "-uall"),
		m.Status,
		"the manifest must carry the status of the tree it describes")
}

// TestReturnRefusesWhenTheTreeChangesBeforeApply is R7: the direct path
// compared the trees and then force-applied them, so a change in between was
// overwritten and the result still matched the manifest. A true failing-first
// test would need this seam in the old code, which it does not have.
func TestReturnRefusesWhenTheTreeChangesBeforeApply(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	f := newReturnFixture(t)

	changed := "package main\n\nfunc main() { println(\"written in the apply window\") }\n"
	f.mover.opts.beforeApply = func() {
		writeFile(t, f.src, "src/main.go", changed, 0o644)
	}

	summary, err := f.mover.MoveToLocal(ctx, f.sessionID)
	require.Error(t, err)
	require.ErrorIs(t, err, ErrTreeChanged)
	require.Equal(t, "direct", summary.Mode)

	body, rerr := os.ReadFile(filepath.Join(f.src, "src/main.go"))
	require.NoError(t, rerr)
	require.Equal(t, changed, string(body), "the re-check must refuse before the cloud tree overwrites the change")
	_, statErr := os.Stat(filepath.Join(f.src, "cloud-scratch", "note.txt"))
	require.True(t, os.IsNotExist(statErr), "no cloud file may be installed")
}
