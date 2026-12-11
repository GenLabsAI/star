package session

import (
	"fmt"
	"os"
	"strings"

	"github.com/charmbracelet/crush/internal/machine"
)

// ReadOnlyReason says why a thread cannot take a new turn here. A thread
// is read-only for one reason only: it was created on another computer.
// An empty string means the thread can continue.
//
// A thread that records no machine was written before sessions carried
// one, so it is treated as this machine's own and left writable.
func ReadOnlyReason(s Session) string {
	from := strings.TrimSpace(s.Machine)
	if from == "" || from == machine.Name() {
		return ""
	}
	return fmt.Sprintf(
		"This thread is from %s. It is readable here, but it can only continue on %s.",
		from, from,
	)
}

// IsReadOnly reports whether the thread is read-only here.
func IsReadOnly(s Session) bool {
	return ReadOnlyReason(s) != ""
}

// EnsureWorkingDir recreates a thread's working directory when something
// deleted it, so the thread carries on in an empty directory instead of
// locking the user out. A thread that records no directory is left alone:
// it works wherever Star was started.
func EnsureWorkingDir(s Session) error {
	dir := strings.TrimSpace(s.WorkingDir)
	if dir == "" {
		return nil
	}
	if info, err := os.Stat(dir); err == nil && info.IsDir() {
		return nil
	}
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return fmt.Errorf("recreating the thread's directory %s: %w", dir, err)
	}
	return nil
}
