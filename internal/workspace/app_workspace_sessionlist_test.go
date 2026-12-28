package workspace

import (
	"testing"
	"time"

	"github.com/charmbracelet/crush/internal/session"
	"github.com/charmbracelet/crush/internal/threads"
	"github.com/stretchr/testify/require"
)

// TestMergeSessionListPutsLocalCloudAndTeamTogether covers the one list:
// a local session that is bound to a cloud thread shows once with the cloud
// mark, an account cloud thread with no local copy is opened from the
// account, a team thread is marked with its team, and a plain local session
// stays this device.
func TestMergeSessionListPutsLocalCloudAndTeamTogether(t *testing.T) {
	t.Parallel()

	now := time.Date(2026, 12, 27, 12, 0, 0, 0, time.UTC)
	stamp := func(offset time.Duration) string {
		return now.Add(-offset).Format(time.RFC3339)
	}
	local := []session.Session{
		{ID: "local-plain", Title: "Local notes", UpdatedAt: now.Add(-time.Hour).Unix()},
		{ID: "local-cloud", Title: "Moved here", UpdatedAt: now.Add(-2 * time.Hour).Unix()},
		{ID: "local-team", Title: "Our shared thread", UpdatedAt: now.Add(-3 * time.Hour).Unix()},
	}
	account := []threads.Thread{
		{ID: "t-cloud-bound", Source: "cloud", Title: "Moved here", AccountSection: "yours", UpdatedAt: stamp(2 * time.Hour)},
		{ID: "t-cloud-new", Source: "cloud", Title: "Cloud on another laptop", AccountSection: "yours", UpdatedAt: stamp(30 * time.Minute)},
		{ID: "t-local-other", Source: "local", Title: "Local run on another laptop", AccountSection: "yours", UpdatedAt: stamp(45 * time.Minute)},
		{ID: "t-team-cloud", Source: "cloud", Title: "Team cloud", AccountSection: "team", TeamID: "team-1", TeamName: "Alpha", Visibility: "public", UpdatedAt: stamp(10 * time.Minute)},
		{ID: "t-team-local", Source: "local", Title: "Team local", AccountSection: "team", TeamID: "team-1", TeamName: "Alpha", Visibility: "public", UpdatedAt: stamp(4 * time.Hour)},
	}
	bindings := map[string]string{
		"local-cloud": "t-cloud-bound",
		"local-team":  "t-team-local",
	}

	entries := mergeSessionList(local, account, func(id string) string { return bindings[id] })
	byTitle := map[string]SessionListEntry{}
	for _, entry := range entries {
		byTitle[entry.Session.Title] = entry
	}
	require.Len(t, entries, 6, "each thread appears once")

	localNotes := byTitle["Local notes"]
	require.Equal(t, SessionOriginDevice, localNotes.Origin)
	require.Equal(t, "this device", localNotes.Location)
	require.False(t, localNotes.FromAccount)

	moved := byTitle["Moved here"]
	require.Equal(t, SessionOriginCloud, moved.Origin)
	require.Equal(t, "cloud", moved.Location)
	require.False(t, moved.FromAccount, "the bound local session opens as a local row")
	require.Equal(t, "local-cloud", moved.Session.ID)

	cloudNew := byTitle["Cloud on another laptop"]
	require.Equal(t, SessionOriginCloud, cloudNew.Origin)
	require.Equal(t, "cloud", cloudNew.Location)
	require.True(t, cloudNew.FromAccount)
	require.False(t, cloudNew.ReadOnly)
	require.Equal(t, "yours", cloudNew.Section)
	require.Equal(t, "t-cloud-new", cloudNew.ThreadID)

	localOther := byTitle["Local run on another laptop"]
	require.Equal(t, "local, read-only", localOther.Location)
	require.True(t, localOther.ReadOnly, "a local run from another device is read-only here")
	require.Equal(t, "yours", localOther.Section)
	require.True(t, localOther.FromAccount)

	teamCloud := byTitle["Team cloud"]
	require.Equal(t, SessionOriginTeam, teamCloud.Origin)
	require.Equal(t, "team Alpha", teamCloud.Location)
	require.Equal(t, "Alpha", teamCloud.Team)
	require.Equal(t, "team", teamCloud.Section)
	require.True(t, teamCloud.FromAccount)

	teamLocal := byTitle["Our shared thread"]
	require.Equal(t, SessionOriginTeam, teamLocal.Origin)
	require.Equal(t, "team Alpha", teamLocal.Location)
	require.Equal(t, "local-team", teamLocal.Session.ID)
	require.False(t, teamLocal.FromAccount)

	// Newest activity first.
	require.Equal(t, "Team cloud", entries[0].Session.Title)
	require.Equal(t, "Cloud on another laptop", entries[1].Session.Title)
}

// TestMergeSessionListSignedOutShowsLocalOnly proves signed out keeps today's
// list: local threads only, each marked this device.
func TestMergeSessionListSignedOutShowsLocalOnly(t *testing.T) {
	t.Parallel()

	local := []session.Session{
		{ID: "a", Title: "Alpha"},
		{ID: "b", Title: "Beta"},
	}
	entries := mergeSessionList(local, nil, nil)
	require.Len(t, entries, 2)
	for _, entry := range entries {
		require.Equal(t, SessionOriginDevice, entry.Origin)
		require.Equal(t, "this device", entry.Location)
		require.False(t, entry.FromAccount)
	}
}
