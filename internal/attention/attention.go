// Package attention coordinates the "a run needs you" notices between the
// Star processes that can show them: the terminal UI and the agent process
// that Star Desktop drives over ACP.
//
// Two problems live here. Times when a run finishes, fails, or stops to ask
// something must produce one notice even when several Star processes watch
// the same session, such as two terminal windows on one server. And the
// terminal must stay quiet while Star Desktop is showing a session, because
// Paseo, the desktop app, sends its own notice for it; both would otherwise
// announce the same event.
package attention

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"os"
	"path/filepath"
	"time"

	"github.com/charmbracelet/crush/internal/config"
)

// Kind says why the user is needed.
type Kind string

const (
	// KindDone means a run finished its turn.
	KindDone Kind = "done"
	// KindFailed means a run ended with an error.
	KindFailed Kind = "failed"
	// KindNeedsAnswer means a run is blocked on a permission request or a
	// question.
	KindNeedsAnswer Kind = "needs_answer"
)

const (
	// ClaimTTL is how long a claim keeps the other processes quiet. It only
	// has to cover the seconds between two observers of one event, so a
	// generous span costs nothing: an old claim is simply dropped.
	ClaimTTL = 10 * time.Minute
	// PresenceRefresh is how often Star Desktop's agent process re-states
	// which sessions are open, and PresenceTTL how long such a statement
	// counts. A crashed desktop process stops refreshing, so its sessions
	// stop suppressing terminal notices shortly after.
	PresenceRefresh = 30 * time.Second
	PresenceTTL     = 90 * time.Second
)

// Event is one moment that needs the user. TurnID names the specific turn,
// permission request, or question, so two turns of one session each get
// their own notice.
type Event struct {
	SessionID string
	Kind      Kind
	TurnID    string
}

// key identifies the event across processes.
func (e Event) key() string {
	return e.SessionID + "\x00" + string(e.Kind) + "\x00" + e.TurnID
}

// Dir returns the directory the Star processes share for this coordination.
// It sits beside the global data config so it follows the same overrides.
func Dir() string {
	return filepath.Join(filepath.Dir(config.GlobalConfigData()), "attention")
}

// Claim reports whether this process is the one that should send the notice
// for e, and records the claim when it is. The claim is a file created with
// O_EXCL, which the operating system makes atomic, so exactly one process
// wins however many race for it. A claim older than ClaimTTL is stale and may
// be taken over; the other processes then stay quiet.
//
// A claim that cannot be written, or a claim taken over, is reported as won:
// a missed notice is worse for the user than a rare duplicate.
func Claim(dir string, e Event) bool {
	claims := filepath.Join(dir, "claims")
	if err := os.MkdirAll(claims, 0o700); err != nil {
		slog.Debug("Failed to create the attention directory", "error", err)
		return true
	}
	path := filepath.Join(claims, fileName(e.key())+".claim")
	// Two attempts: the first may find a stale claim, which it removes so
	// the second can create the file.
	for range 2 {
		f, err := os.OpenFile(path, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0o600)
		if err == nil {
			fmt.Fprintf(f, "%s\t%d\t%s\n", e.key(), os.Getpid(), time.Now().UTC().Format(time.RFC3339))
			_ = f.Close()
			prune(claims, ClaimTTL)
			return true
		}
		if !errors.Is(err, os.ErrExist) {
			slog.Debug("Failed to claim the attention notice", "error", err)
			return true
		}
		info, statErr := os.Stat(path)
		if statErr != nil {
			continue // It vanished between the create and the stat.
		}
		if time.Since(info.ModTime()) < ClaimTTL {
			return false
		}
		_ = os.Remove(path)
	}
	return false
}

// presenceStmt is what a desktop agent process writes for a session it has
// open.
type presenceStmt struct {
	SessionID string    `json:"session_id"`
	PID       int       `json:"pid"`
	Updated   time.Time `json:"updated"`
}

// AnnounceDesktop states that Star Desktop is showing sessionID. The desktop
// agent process calls it for every session it holds and refreshes it on the
// PresenceRefresh cadence while it runs.
func AnnounceDesktop(dir, sessionID string) {
	if sessionID == "" {
		return
	}
	presence := filepath.Join(dir, "desktop")
	if err := os.MkdirAll(presence, 0o700); err != nil {
		slog.Debug("Failed to create the attention directory", "error", err)
		return
	}
	data, err := json.Marshal(presenceStmt{
		SessionID: sessionID,
		PID:       os.Getpid(),
		Updated:   time.Now().UTC(),
	})
	if err != nil {
		return
	}
	path := filepath.Join(presence, fileName(sessionID)+".json")
	if err := os.WriteFile(path, append(data, '\n'), 0o600); err != nil {
		slog.Debug("Failed to record desktop presence", "error", err)
	}
}

// WithdrawDesktop states that Star Desktop no longer shows sessionID.
func WithdrawDesktop(dir, sessionID string) {
	if sessionID == "" {
		return
	}
	_ = os.Remove(filepath.Join(dir, "desktop", fileName(sessionID)+".json"))
}

// DesktopActive reports whether Star Desktop is showing sessionID, so the
// terminal can leave the notice to it. A statement older than PresenceTTL
// belongs to a process that is gone; it is dropped and does not count.
func DesktopActive(dir, sessionID string) bool {
	if sessionID == "" {
		return false
	}
	path := filepath.Join(dir, "desktop", fileName(sessionID)+".json")
	data, err := os.ReadFile(path)
	if err != nil {
		return false
	}
	var stmt presenceStmt
	if err := json.Unmarshal(data, &stmt); err != nil {
		return false
	}
	if time.Since(stmt.Updated) > PresenceTTL {
		_ = os.Remove(path)
		return false
	}
	return true
}

// fileName turns an arbitrary key into a portable file name.
func fileName(key string) string {
	sum := sha256.Sum256([]byte(key))
	return hex.EncodeToString(sum[:12])
}

// prune removes claims older than ttl so the directory does not grow without
// bound. Failures are ignored: a leftover file only costs a later overwrite.
func prune(dir string, ttl time.Duration) {
	entries, err := os.ReadDir(dir)
	if err != nil {
		return
	}
	for _, entry := range entries {
		info, err := entry.Info()
		if err != nil || time.Since(info.ModTime()) < ttl {
			continue
		}
		_ = os.Remove(filepath.Join(dir, entry.Name()))
	}
}
