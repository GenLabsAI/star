package cloud

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/charmbracelet/crush/internal/config"
)

// sessionFileName is the credentials file Star writes after a successful
// `star login`. It sits next to the global config so a machine that
// already has a Star config keeps every credential in one place.
const sessionFileName = "deca-session.json"

// storedSession is the on-disk shape of the signed-in GenLabs session.
type storedSession struct {
	SessionID string    `json:"session_id"`
	SavedAt   time.Time `json:"saved_at"`
}

// sessionStorePath returns the path of the saved-session file.
func sessionStorePath() (string, error) {
	cfg := config.GlobalConfig()
	if cfg == "" {
		return "", errors.New("Cannot locate the Star config directory")
	}
	return filepath.Join(filepath.Dir(cfg), sessionFileName), nil
}

// StoredSessionID returns the session id saved by `star login`, or
// an empty string when Star has never signed in on this machine.
func StoredSessionID() string {
	path, err := sessionStorePath()
	if err != nil {
		return ""
	}
	data, err := os.ReadFile(path)
	if err != nil {
		return ""
	}
	var stored storedSession
	if err := json.Unmarshal(data, &stored); err != nil {
		return ""
	}
	return strings.TrimSpace(stored.SessionID)
}

// SaveSessionID persists a GenLabs web session id so cloud runs can use it
// without any environment variable. The file is private to the user, like
// the API keys already stored in the global config.
func SaveSessionID(sessionID string) error {
	sessionID = strings.TrimSpace(sessionID)
	if sessionID == "" {
		return errors.New("refusing to save an empty GenLabs session id")
	}
	path, err := sessionStorePath()
	if err != nil {
		return err
	}
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		return fmt.Errorf("Failed to create the Star config directory: %w", err)
	}
	data, err := json.MarshalIndent(storedSession{
		SessionID: sessionID,
		SavedAt:   time.Now().UTC(),
	}, "", "  ")
	if err != nil {
		return fmt.Errorf("Failed to encode the GenLabs session: %w", err)
	}
	data = append(data, '\n')

	// Write beside the target and rename, so a crash mid-write never leaves
	// a truncated credential behind.
	tmp := path + ".tmp"
	if err := os.WriteFile(tmp, data, 0o600); err != nil {
		return fmt.Errorf("Failed to write the GenLabs session: %w", err)
	}
	if err := os.Rename(tmp, path); err != nil {
		_ = os.Remove(tmp)
		return fmt.Errorf("Failed to save the GenLabs session: %w", err)
	}
	_ = os.Chmod(path, 0o600)
	return nil
}

// ClearSessionID removes the saved session. A missing file is not an error:
// signing out twice is still signing out.
func ClearSessionID() error {
	path, err := sessionStorePath()
	if err != nil {
		return err
	}
	if err := os.Remove(path); err != nil && !os.IsNotExist(err) {
		return fmt.Errorf("Failed to remove the saved GenLabs session: %w", err)
	}
	return nil
}

// SessionCredential is the signed-in credential Star sends on user-side
// calls: the session id saved by `star login`, or an explicit
// DECA_SESSION_ID. It is empty on a machine that never signed in.
func SessionCredential() string { return sessionID() }

// sessionID resolves the credential Star uses on user-side cloud calls: an
// explicit DECA_SESSION_ID wins, then the one saved at login.
func sessionID() string {
	if sid := strings.TrimSpace(os.Getenv("DECA_SESSION_ID")); sid != "" {
		return sid
	}
	return StoredSessionID()
}
