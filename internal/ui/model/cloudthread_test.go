package model

import (
	"encoding/json"
	"errors"
	"strings"
	"testing"

	"github.com/charmbracelet/crush/internal/cloud"
	"github.com/charmbracelet/crush/internal/threads"
	"github.com/stretchr/testify/require"
)

// A viewer or commenter can read the thread but cannot prompt, answer, or
// cancel, and gets a plain reason. Unknown roles stay allowed until the hub
// answers 403, which then blocks with its own plain reason.
func TestHubRolesBlockNonPrompters(t *testing.T) {
	u := &UI{hubRoles: map[string]string{}}

	u.noteHubRole("t-view", "view")
	require.False(t, u.hubCanPrompt("t-view"))
	require.Contains(t, u.hubPermissionMessage("t-view"), "shared with you as view")
	require.Contains(t, u.hubPermissionMessage("t-view"), "cannot prompt, answer, or stop")

	u.noteHubRole("t-comment", "comment")
	require.False(t, u.hubCanPrompt("t-comment"))
	require.Contains(t, u.hubPermissionMessage("t-comment"), "shared with you as comment")

	u.noteHubRole("t-prompt", "prompt")
	require.True(t, u.hubCanPrompt("t-prompt"))

	// An older hub without a role field stays allowed until a 403.
	require.True(t, u.hubCanPrompt("t-unknown"))
	require.True(t, u.noteHubForbidden("t-unknown", &cloud.HubHTTPError{Status: 403}))
	require.False(t, u.hubCanPrompt("t-unknown"))
	require.Contains(t, u.hubPermissionMessage("t-unknown"), "HTTP 403")
	require.True(t, u.noteHubForbidden("t-local", &cloud.HubHTTPError{Status: 403, Code: "local_run_read_only", Message: "This run is local and only the device that started it can control it"}))
	require.Contains(t, u.hubPermissionMessage("t-local"), "only the device that started it")
	require.NotContains(t, u.hubPermissionMessage("t-local"), "no permission")
	require.False(t, u.noteHubForbidden("t-unknown", &cloud.HubHTTPError{Status: 500}))
	require.False(t, u.noteHubForbidden("t-unknown", errors.New("network")))
}

// Opening a [local, read-only] row marks the thread read-only before any hub
// frame arrives, so loadSessionMsg can add the Local line at open and prompts
// are refused with the same wording.
func TestLocalReadOnlyRowShowsNoticeAtOpen(t *testing.T) {
	u := newProgramStatusUI(t)
	u.hubThreads = map[string]string{"sess-1": "t-local"}

	before := u.chat.list.Len()
	u.markHubLocalReadOnly("t-local")
	require.False(t, u.hubCanPrompt("t-local"))
	require.Equal(t, hubLocalReadOnlyMessage, u.hubLocalReadOnly["t-local"])
	require.NotNil(t, u.hubLocalReadOnlyNotice("t-local"))
	require.Equal(t, before+1, u.chat.list.Len(), "the Local notice line is added to the chat")

	// Threads that are not marked read-only add nothing.
	require.Nil(t, u.hubLocalReadOnlyNotice("t-cloud"))
	require.Equal(t, before+1, u.chat.list.Len())
}

// A finished run can still carry a stale pending_question in its state
// payload. It must not open a question form; only an active run can ask.
func TestHubQuestionIgnoredOnFinishedRun(t *testing.T) {
	u := &UI{}
	state := cloud.HubState{
		ThreadID:        "thread-1",
		RunID:           "run-1",
		State:           "done",
		PendingQuestion: json.RawMessage(`{"id":"q1","method":"ask","text":"Stale?","options":[{"id":"yes","label":"yes"}]}`),
	}
	require.NotNil(t, cloud.ParseHubQuestion(state.PendingQuestion))
	require.Empty(t, u.applyHubQuestion("sess-1", "thread-1", state))
	require.Empty(t, u.hubQuestionBatch)
	require.Nil(t, u.activeInline)
}

// A waiting question shows its waiting line once while it waits, even
// when the state and question frames arrive again, and removes it when
// the wait ends.
func TestHubWaitingNoticeShownOnceAndCleared(t *testing.T) {
	u := newProgramStatusUI(t)
	u.hubThreads = map[string]string{"sess-1": "thread-1"}
	state := cloud.HubState{
		ThreadID:        "thread-1",
		RunID:           "run-1",
		State:           "waiting",
		PendingQuestion: json.RawMessage(`{"id":"q1","method":"ask","text":"Approve?","options":[{"id":"yes","label":"yes"},{"id":"no","label":"no"}]}`),
	}
	before := u.chat.list.Len()
	require.NotEmpty(t, u.applyHubQuestion("sess-1", "thread-1", state))
	id := u.hubWaitingNoticeID
	require.NotEmpty(t, id)
	require.Equal(t, before+1, u.chat.list.Len())
	require.NotNil(t, u.chat.MessageItem(id))

	// The same question arriving again, with or without the run id,
	// must not add a second waiting line.
	require.Empty(t, u.applyHubQuestion("sess-1", "thread-1", state))
	questionFrame := cloud.HubState{ThreadID: "thread-1", State: "waiting", PendingQuestion: state.PendingQuestion}
	require.Empty(t, u.applyHubQuestion("sess-1", "thread-1", questionFrame))
	require.Equal(t, before+1, u.chat.list.Len())

	// The wait ends when the run finishes; the waiting line goes away.
	done := cloud.HubState{ThreadID: "thread-1", RunID: "run-1", State: "done"}
	u.applyHubQuestion("sess-1", "thread-1", done)
	require.Empty(t, u.hubWaitingNoticeID)
	require.Nil(t, u.chat.MessageItem(id))
	require.Equal(t, before, u.chat.list.Len())
}

// A local run is read-only everywhere except on the device that started
// it. The view blocks prompt, answer and cancel before any request and
// says plainly why; the same device keeps control.
func TestLocalRunReadOnly(t *testing.T) {
	localRun := func(device string) cloud.HubState {
		return cloud.HubState{
			ThreadID: "t-local",
			RunID:    "run-local",
			State:    "running",
			Run:      &cloud.HubRun{ID: "run-local", State: "running", Local: true, DeviceID: device},
		}
	}

	readOnly, message := hubLocalRunReadOnly(localRun("other-device"), "this-device")
	require.True(t, readOnly)
	require.Equal(t, hubLocalReadOnlyMessage, message)
	require.Contains(t, message, "another device")
	require.Contains(t, message, "only the device that started it")

	readOnly, _ = hubLocalRunReadOnly(localRun("this-device"), "this-device")
	require.False(t, readOnly, "the device that started the run keeps control")

	readOnly, _ = hubLocalRunReadOnly(localRun(""), "this-device")
	require.True(t, readOnly, "a local run with no device id cannot be controlled from here")

	cloudState := cloud.HubState{ThreadID: "t-cloud", State: "running", Run: &cloud.HubRun{ID: "r", State: "running"}}
	readOnly, _ = hubLocalRunReadOnly(cloudState, "this-device")
	require.False(t, readOnly, "a cloud run is controlled by account permission, not by device")

	u := &UI{hubRoles: map[string]string{}}
	require.True(t, u.noteHubLocalRun("t-local", localRun("other-device")))
	require.False(t, u.hubCanPrompt("t-local"))
	require.Equal(t, hubLocalReadOnlyMessage, u.hubPermissionMessage("t-local"))

	// A repeated state for the same local run does not add a second notice.
	require.False(t, u.noteHubLocalRun("t-local", localRun("other-device")))
	require.False(t, u.hubCanPrompt("t-local"))

	// The hub's own 403 code gives the same plain local reason.
	v := &UI{hubRoles: map[string]string{}}
	require.True(t, v.noteHubForbidden("t-denied", &cloud.HubHTTPError{Status: 403, Code: "local_run_read_only"}))
	require.False(t, v.hubCanPrompt("t-denied"))
	require.Equal(t, hubLocalReadOnlyMessage, v.hubPermissionMessage("t-denied"))

	// A state frame with no run does not clear the local block or add a
	// second notice.
	require.False(t, u.noteHubLocalRun("t-local", cloud.HubState{ThreadID: "t-local", State: "done"}))
	require.False(t, u.hubCanPrompt("t-local"))

	// Once the thread shows a non-local run, the read-only block clears.
	require.False(t, u.noteHubLocalRun("t-local", cloudState))
	require.True(t, u.hubCanPrompt("t-local"))
}

func TestHubStateNameAndActive(t *testing.T) {
	require.True(t, hubStateActive(cloud.HubState{State: "waiting"}))
	require.True(t, hubStateActive(cloud.HubState{State: "", RunState: "running"}))
	require.True(t, hubStateActive(cloud.HubState{State: "done", Live: true}))
	require.False(t, hubStateActive(cloud.HubState{State: "done"}))
	require.False(t, hubStateActive(cloud.HubState{State: "stopped"}))
	require.False(t, hubStateActive(cloud.HubState{State: "failed", Live: true, Attached: true}))
	require.Equal(t, "failed", hubStateName(cloud.HubState{RunState: "failed"}))
	ev := threads.Event{
		Kind:    threads.EventKindAction,
		Payload: json.RawMessage(`{"action":"prompt","actor":{"user_id":"owner@example.com"}}`),
	}
	text := hubThreadActionText(ev)
	require.True(t, strings.Contains(text, "Prompt sent"))
	require.True(t, strings.Contains(text, "owner@example.com"))

	failed := hubThreadActionText(threads.Event{
		Kind:    threads.EventKindAction,
		Payload: json.RawMessage(`{"action":"run_failed","actor":"cloud-runner"}`),
	})
	require.Equal(t, cloud.RunFailedMessage, failed)
	require.NotContains(t, failed, "cloud-runner")

	stopped := hubThreadActionText(threads.Event{
		Kind:    threads.EventKindAction,
		Payload: json.RawMessage(`{"action":"run_stopped","actor":"cloud-runner"}`),
	})
	require.Equal(t, cloud.RunStoppedMessage, stopped)
	require.NotContains(t, stopped, "cloud-runner")
}
