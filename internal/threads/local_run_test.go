package threads

import (
	"context"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
)

// TestLocalRunRegistersWithStableDeviceIDAndIsIdempotent proves a local
// turn registers with the laptop's saved device id, a repeated start or
// restart updates the same run instead of duplicating it.
func TestLocalRunRegistersWithStableDeviceIDAndIsIdempotent(t *testing.T) {
	t.Parallel()

	fake := newFakeAPI(t)
	dataDir := t.TempDir()
	client := fake.start(t)
	ctx := context.Background()

	recorder := NewRecorder(dataDir, "", "box-1")
	recorder.UseClient(client, testProject)
	recorder.TurnStarted(ctx, "sess-1", "deca-2.6-mini")

	runID := recorder.RunID("sess-1")
	require.NotEmpty(t, runID)
	deviceID := recorder.DeviceID()
	require.NotEmpty(t, deviceID)

	require.Len(t, fake.runs, 1)
	for _, run := range fake.runs {
		require.Equal(t, runID, run.ID)
		require.Equal(t, deviceID, run.DeviceID)
		require.True(t, run.Local)
		require.Equal(t, RunRunning, run.State)
	}

	// A repeated start while the turn is active updates the same run.
	recorder.TurnStarted(ctx, "sess-1", "deca-2.6-mini")
	require.Len(t, fake.runs, 1)
	require.Equal(t, runID, recorder.RunID("sess-1"))
	require.Len(t, fake.registers, 2)
	require.True(t, fake.registers[0])
	require.False(t, fake.registers[1])

	// A new recorder on the same data directory keeps the device id and
	// updates the same active run.
	reloaded := NewRecorder(dataDir, "", "box-1")
	reloaded.UseClient(client, testProject)
	require.Equal(t, deviceID, reloaded.DeviceID())
	reloaded.TurnStarted(ctx, "sess-1", "deca-2.6-mini")
	require.Len(t, fake.runs, 1)
	require.Equal(t, runID, reloaded.RunID("sess-1"))
	require.Len(t, fake.registers, 3)
	require.False(t, fake.registers[2])

	data, err := os.ReadFile(filepath.Join(dataDir, indexDirName, deviceIDFileName))
	require.NoError(t, err)
	require.Equal(t, deviceID, strings.TrimSpace(string(data)))

	recorder.FinishRun(ctx, "sess-1", "", false)
}

// TestLocalRunControlCallsSendDeviceHeader checks the register, state
// patch and heartbeat calls carry the same device id the run registered
// with.
func TestLocalRunControlCallsSendDeviceHeader(t *testing.T) {
	t.Parallel()

	fake := newFakeAPI(t)
	fake.withHeartbeat = true
	client := fake.start(t)
	ctx := context.Background()

	recorder := NewRecorder(t.TempDir(), "", "box-1")
	recorder.SetLease(10*time.Millisecond, time.Second)
	recorder.UseClient(client, testProject)
	recorder.TurnStarted(ctx, "sess-1", "deca-2.6-mini")
	deviceID := recorder.DeviceID()

	recorder.RunWaiting(ctx, "sess-1")
	recorder.RunRunning(ctx, "sess-1")
	require.Eventually(t, func() bool {
		fake.mu.Lock()
		defer fake.mu.Unlock()
		for _, call := range fake.calls {
			if strings.HasSuffix(call.path, "/heartbeat") {
				return true
			}
		}
		return false
	}, time.Second, 5*time.Millisecond, "the local run must send a heartbeat")
	recorder.FinishRun(ctx, "sess-1", "", false)

	fake.mu.Lock()
	defer fake.mu.Unlock()
	var sawRegister, sawPatch, sawHeartbeat bool
	for _, call := range fake.calls {
		switch {
		case call.method == http.MethodPost && strings.HasSuffix(call.path, "/runs/register"):
			sawRegister = true
			require.Equal(t, deviceID, call.deviceID)
		case call.method == http.MethodPost && strings.HasSuffix(call.path, "/heartbeat"):
			sawHeartbeat = true
			require.Equal(t, deviceID, call.deviceID)
		case call.method == http.MethodPatch && strings.HasPrefix(call.path, "/deca/v1/runs/"):
			sawPatch = true
			require.Equal(t, deviceID, call.deviceID)
		}
	}
	require.True(t, sawRegister)
	require.True(t, sawPatch)
	require.True(t, sawHeartbeat)
}

// TestCloudRunControlCallsHaveNoDeviceHeader keeps cloud runs unchanged:
// they are created and patched without a device id.
func TestCloudRunControlCallsHaveNoDeviceHeader(t *testing.T) {
	t.Parallel()

	fake := newFakeAPI(t)
	client := fake.start(t)
	recorder := NewRecorder(t.TempDir(), "", "cloud-box")
	recorder.UseClient(client, testProject)
	ctx := context.Background()

	_, runID, _ := recorder.StartCloudRun(ctx, "sess-cloud", "deca-2.6-mini")
	require.NotEmpty(t, runID)
	recorder.FinishRun(ctx, "sess-cloud", "", false)

	fake.mu.Lock()
	defer fake.mu.Unlock()
	for _, call := range fake.calls {
		if strings.Contains(call.path, "/runs") || strings.HasPrefix(call.path, "/deca/v1/runs/") {
			require.Empty(t, call.deviceID, "cloud control calls carry no device header")
		}
	}
}

// TestSignedOutLocalRunMakesNoAccountCalls proves a signed-out local turn
// still runs locally and never touches the account.
func TestSignedOutLocalRunMakesNoAccountCalls(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("XDG_CONFIG_HOME", filepath.Join(home, "config"))
	t.Setenv("CRUSH_GLOBAL_CONFIG", filepath.Join(home, "config", "crush"))
	t.Setenv("DECA_SESSION_ID", "")
	t.Setenv("DECA_API_KEY", "")

	fake := newFakeAPI(t)
	_ = fake.start(t)
	dataDir := t.TempDir()
	recorder := NewRecorder(dataDir, "", "box-1")
	require.NoError(t, recorder.Attach(context.Background()))
	require.False(t, recorder.SignedIn())

	ctx := context.Background()
	recorder.TurnStarted(ctx, "sess-1", "deca-2.6-mini")
	recorder.RunWaiting(ctx, "sess-1")
	recorder.FinishRun(ctx, "sess-1", "", false)
	require.Empty(t, recorder.RunID("sess-1"))
	require.Empty(t, recorder.ThreadID(ctx, "sess-1"))
	require.Zero(t, fake.requests, "signed out touches no network")

	_, err := os.Stat(filepath.Join(dataDir, indexDirName, deviceIDFileName))
	require.True(t, os.IsNotExist(err), "signed out makes no device id")
}
