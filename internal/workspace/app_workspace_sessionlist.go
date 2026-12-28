package workspace

// The terminal session list (ctrl+s) shows one list per account: local
// threads on this machine, the account's cloud threads, and the team
// threads the account may see. Signed out it lists local threads only.
// The server decides who may read or prompt each thread; this file only
// merges rows and names where each thread lives.

import (
	"context"
	"log/slog"
	"strings"
	"time"

	"github.com/charmbracelet/crush/internal/session"
	"github.com/charmbracelet/crush/internal/threads"
)

// SessionOrigin says where a listed thread lives.
type SessionOrigin string

const (
	// SessionOriginDevice is a local thread on this machine.
	SessionOriginDevice SessionOrigin = "device"
	// SessionOriginCloud is an account cloud thread.
	SessionOriginCloud SessionOrigin = "cloud"
	// SessionOriginTeam is a thread that belongs to a team.
	SessionOriginTeam SessionOrigin = "team"
)

// SessionListEntry is one row of the merged session list. FromAccount is
// true when the row is not in the local store yet and must be opened from
// the account. Team is the team name for a team thread.
type SessionListEntry struct {
	Session     session.Session
	Origin      SessionOrigin
	Location    string
	ThreadID    string
	Team        string
	Visibility  string
	Section     string
	ReadOnly    bool
	FromAccount bool
}

// SessionList returns local sessions and, when signed in, the account's
// cloud threads and team threads in one list. A local session already
// bound to an account thread is shown once, marked with where that thread
// lives. When the account cannot be read, the local rows are still
// returned so the list keeps working.
func (w *AppWorkspace) SessionList(ctx context.Context) ([]SessionListEntry, error) {
	if w == nil || w.app == nil || w.app.Sessions == nil {
		return nil, nil
	}
	local, err := w.app.Sessions.List(ctx)
	if err != nil {
		return nil, err
	}
	recorder := w.app.Threads
	signedIn := recorder != nil && recorder.SignedIn()
	var account []threads.Thread
	if signedIn {
		account, err = recorder.AccountThreads(ctx)
		if err != nil {
			slog.Warn("Failed to list account threads for the session list", "error", err)
			account = nil
		}
	}
	var threadFor func(string) string
	if signedIn && recorder != nil {
		threadFor = recorder.ThreadIDFor
	}
	return mergeSessionList(local, account, threadFor), nil
}

// mergeSessionList combines local sessions with account threads. threadFor
// names the account thread a local session is bound to, or empty. A local
// session already bound to an account thread is shown once and marked with
// where that thread lives; account threads with no local copy are appended as
// open-from-account rows. Nil threadFor means signed out: local rows only.
func mergeSessionList(local []session.Session, account []threads.Thread, threadFor func(string) string) []SessionListEntry {
	byThread := make(map[string]threads.Thread, len(account))
	for _, thread := range account {
		byThread[thread.ID] = thread
	}

	seenThread := make(map[string]bool, len(account))
	entries := make([]SessionListEntry, 0, len(local)+len(account))
	for _, sess := range local {
		entry := SessionListEntry{
			Session:  sess,
			Origin:   SessionOriginDevice,
			Location: "this device",
		}
		if threadFor != nil {
			if threadID := threadFor(sess.ID); threadID != "" {
				entry.ThreadID = threadID
				if thread, ok := byThread[threadID]; ok {
					origin, location, team := threadLocation(thread)
					entry.Origin = origin
					entry.Location = location
					entry.Team = team
					entry.Visibility = thread.Visibility
					entry.Section = thread.AccountSection
					if entry.Section == "" {
						if origin == SessionOriginTeam {
							entry.Section = "team"
						} else {
							entry.Section = "yours"
						}
					}
					seenThread[threadID] = true
				}
			}
		}
		entries = append(entries, entry)
	}
	for _, thread := range account {
		if seenThread[thread.ID] {
			continue
		}
		origin, location, team := threadLocation(thread)
		section := strings.TrimSpace(thread.AccountSection)
		if section == "" {
			if origin == SessionOriginTeam {
				section = "team"
			} else {
				section = "yours"
			}
		}
		// A local thread from the account that has no local session on
		// this device was started on another device. It joins the list
		// read-only.
		readOnly := section != "team" && strings.EqualFold(strings.TrimSpace(thread.Source), "local")
		if readOnly {
			location = "local, read-only"
		}
		title := strings.TrimSpace(thread.Title)
		if title == "" {
			switch {
			case origin == SessionOriginTeam:
				title = "(untitled team thread)"
			case readOnly:
				title = "(untitled local thread)"
			default:
				title = "(untitled cloud thread)"
			}
		}
		created := parseThreadTime(thread.CreatedAt)
		updated := parseThreadTime(thread.UpdatedAt)
		if updated == 0 {
			updated = parseThreadTime(thread.LastEventAt)
		}
		if updated == 0 {
			updated = created
		}
		entries = append(entries, SessionListEntry{
			Session: session.Session{
				ID:        "thread:" + thread.ID,
				Title:     title,
				CreatedAt: created,
				UpdatedAt: updated,
			},
			Origin:      origin,
			Location:    location,
			ThreadID:    thread.ID,
			Team:        team,
			Visibility:  thread.Visibility,
			Section:     section,
			ReadOnly:    readOnly,
			FromAccount: true,
		})
	}
	// One list, newest activity first. Equal timestamps keep their order.
	for i := 1; i < len(entries); i++ {
		for j := i; j > 0 && entries[j].Session.UpdatedAt > entries[j-1].Session.UpdatedAt; j-- {
			entries[j], entries[j-1] = entries[j-1], entries[j]
		}
	}
	return entries
}

// threadLocation names where an account thread lives, in plain words.
func threadLocation(thread threads.Thread) (SessionOrigin, string, string) {
	team := strings.TrimSpace(thread.TeamName)
	if team == "" {
		team = strings.TrimSpace(thread.TeamID)
	}
	if team != "" || strings.TrimSpace(thread.TeamID) != "" {
		label := "team"
		if team != "" {
			label = "team " + team
		}
		return SessionOriginTeam, label, team
	}
	if strings.EqualFold(strings.TrimSpace(thread.Source), "cloud") {
		return SessionOriginCloud, "cloud", ""
	}
	return SessionOriginDevice, "this device", ""
}

// parseThreadTime turns an API timestamp into Unix seconds. Zero means
// the timestamp was missing or did not parse.
func parseThreadTime(value string) int64 {
	value = strings.TrimSpace(value)
	if value == "" {
		return 0
	}
	for _, layout := range []string{time.RFC3339Nano, time.RFC3339, "2006-01-02T15:04:05.999999"} {
		if t, err := time.Parse(layout, value); err == nil {
			return t.Unix()
		}
	}
	return 0
}
