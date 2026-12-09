package cmd

import (
	"encoding/json"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/require"
)

func TestCloudOptionsNeedsASignIn(t *testing.T) {
	t.Setenv("DECA_API_KEY", "")
	t.Setenv("DECA_SESSION_ID", "")
	t.Setenv("CRUSH_GLOBAL_DATA", t.TempDir())

	_, err := cloudOptions()
	require.ErrorContains(t, err, "star login", "the error names the one action that fixes it")
}

func TestMachineIDIsStableAndPrivate(t *testing.T) {
	t.Setenv("CRUSH_GLOBAL_DATA", t.TempDir())

	first := machineID()
	require.Len(t, first, 16)
	require.Equal(t, first, machineID(), "the id survives a relaunch")
	require.Equal(t, first, filepath.Base(filepath.Join("x", first)))
}

func TestCloudSessionResultJSON(t *testing.T) {
	body, err := json.Marshal(cloudSessionResult{SessionID: "sess_1", RelayURL: "wss://r", Reused: true})
	require.NoError(t, err)
	require.JSONEq(t, `{"session_id":"sess_1","relay_url":"wss://r","reused":true}`, string(body))
}
