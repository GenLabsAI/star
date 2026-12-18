package model

// Slice 1 of the local-cloud handoff design, as the user sees it: a
// session always says whether it runs locally or on a cloud machine, the
// answer comes from the session's own record rather than a map that
// resets, and the end-of-turn instruction names a command that exists.
//
//		go test ./internal/ui/model -run 'TestSessionPlace|TestCloudWorkReadyNote' -count=1 -v
//	  TUI_SHOT_FILTER=handoff1 go test ./internal/ui/model -run TestHandoffSlice1Screenshots -count=1 -v
//		python3 artifacts/render_tui.py --pattern 'tui-handoff1*.json' artifacts/

import (
	"context"
	"os"
	"path/filepath"
	"testing"

	"github.com/charmbracelet/crush/internal/cloud"
	"github.com/charmbracelet/crush/internal/config"
	"github.com/charmbracelet/crush/internal/db"
	"github.com/charmbracelet/crush/internal/message"
	"github.com/charmbracelet/crush/internal/sessionruntime"
	"github.com/stretchr/testify/require"
)

// openRuntimeDB opens a session database in a fresh directory and returns
// a store over it. Calling it twice with the same directory stands in for
// a second process: same file, new handles, no shared memory.
func openRuntimeDB(t *testing.T, dir string) *sessionruntime.Store {
	t.Helper()
	conn, err := db.Connect(context.Background(), dir)
	require.NoError(t, err)
	t.Cleanup(func() { require.NoError(t, db.Release(dir)) })
	return sessionruntime.NewStore(conn)
}

// cloudCapableTestWorkspace is the stub plus the two capabilities /cloud
// needs: somewhere to persist the location, and a cloud runner to start.
type cloudCapableTestWorkspace struct{ *testWorkspace }

func (w *cloudCapableTestWorkspace) AgentRunCloud(context.Context, string, string, ...message.Attachment) error {
	return nil
}

// runtimeUI builds a harness UI whose workspace can actually persist the
// session's location and accept a cloud mode change.
func runtimeUI(t *testing.T, store *sessionruntime.Store) *UI {
	t.Helper()
	u := NewScreenshotUI(t)
	u.com.Workspace = &cloudCapableTestWorkspace{&testWorkspace{
		cfg:          &config.Config{Options: &config.Options{}},
		runtimeStore: store,
	}}
	u.updateLayoutAndSize()
	return u
}

// TestSessionPlaceSurvivesReload is the bug: a cloud session used to be
// cloud only for the life of the process. Setting cloud mode must write
// the session's record, and a new frontend over the same data directory
// must read it back without any in-memory help.
func TestSessionPlaceSurvivesReload(t *testing.T) {
	dir := t.TempDir()
	ctx := context.Background()

	// First process: the session records that it moved, then a cloud turn
	// names its machine.
	first := runtimeUI(t, openRuntimeDB(t, dir))
	first.setCloudMode("sess-1", true)
	runCmds(first, first.persistSessionWhere("sess-1", true))
	require.True(t, first.cloudModeFor("sess-1"), "cloud mode is on for this process")
	require.Equal(t, PlaceCloud, first.sessionPlaceFor("sess-1"))
	require.NoError(t, openRuntimeDB(t, dir).SetCloudSession(ctx, "sess-1", "3f2a1b9c-dead-beef"))

	// Second process: a brand-new UI with a brand-new store over the same
	// data directory. Nothing is carried over in memory.
	second := runtimeUI(t, openRuntimeDB(t, dir))
	require.False(t, second.cloudModeFor("sess-1"), "sanity: the new process starts empty")

	second.Update(second.loadSessionRuntime("sess-1")())
	require.True(t, second.cloudModeFor("sess-1"), "a cloud session must not come back as local")
	require.Equal(t, PlaceCloud, second.sessionPlaceFor("sess-1"))
	require.Equal(t, "3f2a1b9c", second.cloudMachineFor("sess-1"), "the badge names the machine")
}

// TestSessionPlaceDefaultsToLocal covers the other direction: a session
// that has never run in the cloud is recorded, and reported, as local.
func TestSessionPlaceDefaultsToLocal(t *testing.T) {
	first := runtimeUI(t, openRuntimeDB(t, t.TempDir()))
	require.Equal(t, PlaceLocal, first.sessionPlaceFor("sess-1"))
	require.Empty(t, first.cloudMachineFor("sess-1"))
}

// TestCloudCommandIsOneWay pins the product rule: `/cloud` moves a thread
// up, and nothing in the composer moves it back. A moved thread stays on
// the cloud even when the user types the old off switch.
func TestCloudCommandIsOneWay(t *testing.T) {
	u := runtimeUI(t, openRuntimeDB(t, t.TempDir()))
	u.setCloudMode("sess-1", true)

	handled, cmd := u.handleCloudSubmit("/cloud", nil)
	require.True(t, handled)
	require.NotNil(t, cmd)
	_, movedAgain := cmd().(handoffDoneMsg)
	require.False(t, movedAgain, "a moved thread is not moved again")
	require.True(t, u.cloudModeFor("sess-1"), "there is no way back")

	handled, cmd = u.handleCloudSubmit("/cloud off", nil)
	require.True(t, handled, "the composer answers instead of sending it as a prompt")
	cmd()
	require.True(t, u.cloudModeFor("sess-1"), "/cloud off must not bring the thread home")
}

// TestCloudWorkReadyNoteNamesAHandledCommand pins the fix for the dead
// instruction: the note said `/push`, which the composer does not route,
// so following it typed a prompt instead of publishing the cloud work.
func TestCloudWorkReadyNoteNamesAHandledCommand(t *testing.T) {
	u := runtimeUI(t, openRuntimeDB(t, t.TempDir()))

	require.Contains(t, cloud.CloudWorkReadyNote, "`/cloud push`")
	require.NotContains(t, cloud.CloudWorkReadyNote, "/push`")

	handled, _ := u.handleCloudSubmit("/cloud push", nil)
	require.True(t, handled, "the instruction must name a command the composer handles")

	handled, _ = u.handleCloudSubmit("/push", nil)
	require.False(t, handled, "`/push` has no handler; that is why the note changed")
}

// cloudNoteMessages is a cloud turn: the assistant's closing text, with
// the end-of-turn note appended exactly as the runner writes it with
// appendText when note is true.
func cloudNoteMessages(note bool) []message.Message {
	closing := "The retry helper is in and wired into the uploader."
	if note {
		closing += cloud.CloudWorkReadyNote
	}
	return []message.Message{
		{
			ID:        "note-user",
			SessionID: "sess-1",
			Role:      message.User,
			Parts: []message.ContentPart{message.TextContent{
				Text: "Add the retry to the uploader.",
			}},
			CreatedAt: 1,
		},
		{
			ID:        "note-assistant",
			SessionID: "sess-1",
			Role:      message.Assistant,
			Parts: []message.ContentPart{message.TextContent{
				Text: closing,
			}},
			CreatedAt: 2,
		},
	}
}

func seedCloudNote(u *UI, note bool) {
	_ = u.setSessionMessages(cloudNoteMessages(note))
	u.state = uiChat
	u.focus = uiFocusMain
	u.chat.Focus()
	u.updateLayoutAndSize()
	u.chat.SetSelected(u.chat.Len() - 1)
	u.chat.ScrollToBottom()
}

func TestHandoffSlice1Screenshots(t *testing.T) {
	// These frames are the slice's proof, so they live with it instead of
	// in the shared artifacts root.
	dir := filepath.Join(TUIShotDir(t), "handoff-proof", "slice1", "frames")
	require.NoError(t, os.MkdirAll(dir, 0o755))

	// One data directory, two "processes": the cloud row is written
	// before the shots run, and the reload frame reads it from disk
	// through its own connection.
	dataDir := t.TempDir()
	store := openRuntimeDB(t, dataDir)
	require.NoError(t, store.SetWhere(context.Background(), "sess-1", sessionruntime.WhereCloud))
	require.NoError(t, store.SetCloudSession(context.Background(), "sess-1", "3f2a1b9c-dead-beef"))

	// A session as it looks with no cloud record: local.
	local := TUIShotSetup(func(u *UI) {
		u.setCloudMode("sess-1", false)
		seedCloudNote(u, false)
	})

	// The same session after /cloud on, with the machine it is attached
	// to recorded for this turn.
	cloudSession := TUIShotSetup(func(u *UI) {
		u.setCloudMode("sess-1", true)
		u.applySessionLocation(sessionruntime.Runtime{
			SessionID:      "sess-1",
			Where:          sessionruntime.WhereCloud,
			CloudSessionID: "3f2a1b9c-dead-beef",
			State:          sessionruntime.StateIdle,
		})
		seedCloudNote(u, false)
	})

	// Restart: a new UI, a new store, the same data directory. The badge
	// must be the same, and it must come from the persisted record.
	reloaded := TUIShotSetup(func(u *UI) {
		u.com.Workspace = &testWorkspace{
			cfg:          &config.Config{Options: &config.Options{}},
			runtimeStore: openRuntimeDB(t, dataDir),
		}
		msg := u.loadSessionRuntime("sess-1")()
		require.NotNil(t, msg)
		u.Update(msg)
		seedCloudNote(u, false)
	})

	turnEnd := TUIShotSetup(func(u *UI) {
		u.applySessionLocation(sessionruntime.Runtime{
			SessionID:      "sess-1",
			Where:          sessionruntime.WhereCloud,
			CloudSessionID: "3f2a1b9c-dead-beef",
			State:          sessionruntime.StateIdle,
		})
		seedCloudNote(u, true)
	})

	shots := []TUIShot{
		{Name: "handoff1-local-140", Width: 140, Height: 45, Setup: local},
		{Name: "handoff1-cloud-140", Width: 140, Height: 45, Setup: cloudSession},
		{Name: "handoff1-reloaded-140", Width: 140, Height: 45, Setup: reloaded},
		{Name: "handoff1-turn-end-140", Width: 140, Height: 45, Setup: turnEnd},
	}
	CaptureTUIShots(t, dir, shots)

	// The reload frame is only meaningful if the row it read is cloud.
	rt, err := store.Get(context.Background(), "sess-1")
	require.NoError(t, err)
	require.Equal(t, sessionruntime.WhereCloud, rt.Where)
}

// TestScreenshotHarnessSessionIsLocal keeps the shared harness honest:
// a harness UI with no cloud record shows the LOCAL badge, like a real
// local session does after hydration.
func TestScreenshotHarnessSessionIsLocal(t *testing.T) {
	u := NewScreenshotUI(t)
	require.Equal(t, PlaceLocal, u.sessionPlaceFor("sess-1"))
}
