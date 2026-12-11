package harness

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"sync"
)

// sessionFile is where star remembers each star session's harness session,
// so a later turn can resume the Claude Code conversation instead of
// starting from nothing. It lives in the project's data directory, beside
// the other per-project state.
const sessionFile = "harness-sessions.json"

// store remembers harness session ids, keyed by star session id.
type store struct {
	mu   sync.Mutex
	path string
}

func newStore(dataDir string) *store {
	path := ""
	if dataDir != "" {
		path = filepath.Join(dataDir, sessionFile)
	}
	return &store{path: path}
}

// load returns the harness session id remembered for a star session.
func (s *store) load(starSessionID string) string {
	if s == nil || s.path == "" || starSessionID == "" {
		return ""
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	sessions, err := s.read()
	if err != nil {
		return ""
	}
	return sessions[starSessionID]
}

// save remembers the harness session id for a star session.
func (s *store) save(starSessionID, harnessSessionID string) error {
	if s == nil || s.path == "" || starSessionID == "" || harnessSessionID == "" {
		return nil
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	sessions, err := s.read()
	if err != nil {
		sessions = map[string]string{}
	}
	sessions[starSessionID] = harnessSessionID
	if err := os.MkdirAll(filepath.Dir(s.path), 0o700); err != nil {
		return fmt.Errorf("Failed to create the harness session directory: %w", err)
	}
	data, err := json.MarshalIndent(sessions, "", "  ")
	if err != nil {
		return err
	}
	return os.WriteFile(s.path, data, 0o600)
}

func (s *store) read() (map[string]string, error) {
	data, err := os.ReadFile(s.path)
	if err != nil {
		return nil, err
	}
	sessions := map[string]string{}
	if err := json.Unmarshal(data, &sessions); err != nil {
		return nil, err
	}
	return sessions, nil
}
