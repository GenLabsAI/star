package preview

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"github.com/charmbracelet/crush/internal/config"
)

// Record is one preview as it was reported to the thread. The thread keeps
// records, not just live previews: a link that was handed to the user must
// still be in the conversation after a restart, with a plain statement that
// it ended rather than a link that silently fails.
type Record struct {
	Preview
	// SessionID is the chat thread the preview was published for.
	SessionID string `json:"session_id"`
	// EndedAt is when the preview went away, or zero while it is still
	// believed to be open. A record with EndedAt set is never announced
	// as open again.
	EndedAt time.Time `json:"ended_at,omitzero"`
}

// Live reports whether the record should be described as an open preview.
func (r Record) Live() bool {
	return r.EndedAt.IsZero()
}

// storeMu serializes writes across sessions; the UI writes records from
// commands, never from the event loop alone.
var storeMu sync.Mutex

// storeDir is where preview records live: beside the global config, so a
// thread that is reopened still finds its links.
func storeDir() (string, error) {
	global := config.GlobalConfig()
	if global == "" {
		return "", errors.New("cannot locate the Star config directory")
	}
	return filepath.Join(filepath.Dir(global), "previews"), nil
}

// LoadRecords returns the records saved for a session. A missing or
// unreadable file is not an error: it means the thread never had a preview.
func LoadRecords(sessionID string) []Record {
	if strings.TrimSpace(sessionID) == "" {
		return nil
	}
	dir, err := storeDir()
	if err != nil {
		return nil
	}
	data, err := os.ReadFile(filepath.Join(dir, recordFileName(sessionID)))
	if err != nil {
		return nil
	}
	var records []Record
	if err := json.Unmarshal(data, &records); err != nil {
		return nil
	}
	out := records[:0]
	for _, record := range records {
		if err := record.Validate(); err != nil {
			continue
		}
		out = append(out, record)
	}
	return out
}

// SaveRecords writes the records for one session, replacing what was
// there. Writes go through a temporary file and a rename so a crash never
// leaves a half-written record behind.
func SaveRecords(sessionID string, records []Record) error {
	if strings.TrimSpace(sessionID) == "" {
		return errors.New("refusing to save previews without a session id")
	}
	dir, err := storeDir()
	if err != nil {
		return err
	}
	storeMu.Lock()
	defer storeMu.Unlock()
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return fmt.Errorf("failed to create the preview directory: %w", err)
	}
	if records == nil {
		records = []Record{}
	}
	for i := range records {
		records[i].SessionID = sessionID
	}
	data, err := json.MarshalIndent(records, "", "  ")
	if err != nil {
		return fmt.Errorf("failed to encode previews: %w", err)
	}
	data = append(data, '\n')
	path := filepath.Join(dir, recordFileName(sessionID))
	tmp := path + ".tmp"
	if err := os.WriteFile(tmp, data, 0o600); err != nil {
		return fmt.Errorf("failed to write previews: %w", err)
	}
	if err := os.Rename(tmp, path); err != nil {
		_ = os.Remove(tmp)
		return fmt.Errorf("failed to save previews: %w", err)
	}
	return nil
}

// ClearRecords forgets a session's previews, e.g. once its environment is
// gone and the links no longer mean anything.
func ClearRecords(sessionID string) error {
	dir, err := storeDir()
	if err != nil {
		return err
	}
	storeMu.Lock()
	defer storeMu.Unlock()
	if err := os.Remove(filepath.Join(dir, recordFileName(sessionID))); err != nil && !os.IsNotExist(err) {
		return fmt.Errorf("failed to remove previews: %w", err)
	}
	return nil
}

// recordFileName turns a session id into a file name. Session ids are
// UUIDs, but a name with path separators must never escape the directory.
func recordFileName(sessionID string) string {
	safe := strings.Map(func(r rune) rune {
		switch {
		case r >= 'a' && r <= 'z', r >= 'A' && r <= 'Z', r >= '0' && r <= '9':
			return r
		case r == '-', r == '_':
			return r
		default:
			return '-'
		}
	}, sessionID)
	if len(safe) > 120 {
		safe = safe[:120]
	}
	return safe + ".json"
}
