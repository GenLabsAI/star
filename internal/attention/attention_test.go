package attention_test

import (
	"encoding/json"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/charmbracelet/crush/internal/attention"
	"github.com/stretchr/testify/require"
)

// TestClaimIsWonOnce pins the guard against a double send: of several Star
// processes observing one event, exactly one sends the notice.
func TestClaimIsWonOnce(t *testing.T) {
	t.Parallel()

	dir := t.TempDir()
	e := attention.Event{SessionID: "s1", Kind: attention.KindDone, TurnID: "m1"}

	require.True(t, attention.Claim(dir, e), "the first observer sends the notice")
	require.False(t, attention.Claim(dir, e), "a second observer of the same event stays quiet")
}

// TestClaimSeparatesTurnsAndKinds makes sure the guard does not silence a
// later turn, or a question, just because the session already notified.
func TestClaimSeparatesTurnsAndKinds(t *testing.T) {
	t.Parallel()

	dir := t.TempDir()
	done := attention.Event{SessionID: "s1", Kind: attention.KindDone, TurnID: "m1"}
	require.True(t, attention.Claim(dir, done))

	nextTurn := attention.Event{SessionID: "s1", Kind: attention.KindDone, TurnID: "m2"}
	require.True(t, attention.Claim(dir, nextTurn), "a new turn is a new event")

	question := attention.Event{SessionID: "s1", Kind: attention.KindNeedsAnswer, TurnID: "m2"}
	require.True(t, attention.Claim(dir, question), "a question in the same turn is a new event")
}

// TestClaimTakesOverAStaleClaim covers a process that died between claiming
// and sending: its claim must not silence the session forever.
func TestClaimTakesOverAStaleClaim(t *testing.T) {
	t.Parallel()

	dir := t.TempDir()
	e := attention.Event{SessionID: "s1", Kind: attention.KindFailed, TurnID: "m1"}
	require.True(t, attention.Claim(dir, e))

	claims, err := filepath.Glob(filepath.Join(dir, "claims", "*.claim"))
	require.NoError(t, err)
	require.Len(t, claims, 1)
	old := time.Now().Add(-2 * attention.ClaimTTL)
	require.NoError(t, os.Chtimes(claims[0], old, old))

	require.True(t, attention.Claim(dir, e), "a stale claim is taken over")
}

// TestDesktopPresenceSuppressesThenExpires pins the one-notice rule between
// the two front ends: while Star Desktop shows a session the terminal stays
// quiet, and a desktop process that stops refreshing stops counting.
func TestDesktopPresenceSuppressesThenExpires(t *testing.T) {
	t.Parallel()

	dir := t.TempDir()
	require.False(t, attention.DesktopActive(dir, "s1"), "no desktop statement means the terminal notifies")

	attention.AnnounceDesktop(dir, "s1")
	require.True(t, attention.DesktopActive(dir, "s1"))
	require.False(t, attention.DesktopActive(dir, "s2"), "another session is not suppressed")

	// Rewrite the statement as if the desktop process stopped refreshing.
	presence, err := filepath.Glob(filepath.Join(dir, "desktop", "*.json"))
	require.NoError(t, err)
	require.Len(t, presence, 1)
	stale, err := json.Marshal(map[string]any{
		"session_id": "s1",
		"pid":        0,
		"updated":    time.Now().Add(-2 * attention.PresenceTTL),
	})
	require.NoError(t, err)
	require.NoError(t, os.WriteFile(presence[0], stale, 0o600))

	require.False(t, attention.DesktopActive(dir, "s1"), "a stale statement does not suppress")
	_, err = os.Stat(presence[0])
	require.True(t, os.IsNotExist(err), "the stale statement is dropped")

	attention.AnnounceDesktop(dir, "s1")
	attention.WithdrawDesktop(dir, "s1")
	require.False(t, attention.DesktopActive(dir, "s1"), "a withdrawn session is not suppressed")
}
