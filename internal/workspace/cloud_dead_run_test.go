package workspace

import (
	"testing"
	"time"

	"github.com/charmbracelet/crush/internal/cloud"
	"github.com/charmbracelet/crush/internal/threads"
	"github.com/stretchr/testify/require"
)

func TestHubCloudRunLooksDead(t *testing.T) {
	t.Parallel()
	now := time.Date(2026, 12, 26, 1, 0, 0, 0, time.UTC)
	old := now.Add(-(2*threads.DefaultLeaseTTL + time.Second)).Format(time.RFC3339)
	fresh := now.Add(-10 * time.Second).Format(time.RFC3339)
	run := func(started string) *cloud.HubRun {
		return &cloud.HubRun{ID: "r1", State: "created", StartedAt: started}
	}

	require.True(t, hubCloudRunLooksDead(cloud.HubState{State: "starting", Run: run(old)}, now),
		"a cloud run that never attached after two lease windows is dead")
	require.False(t, hubCloudRunLooksDead(cloud.HubState{State: "starting", Run: run(fresh)}, now),
		"a just-started cloud run gets time to attach")
	require.False(t, hubCloudRunLooksDead(cloud.HubState{State: "starting", Live: true, Run: run(old)}, now),
		"a live run is not dead")
	require.False(t, hubCloudRunLooksDead(cloud.HubState{State: "starting", Attached: true, Run: run(old)}, now),
		"an attached run is not dead")
	require.False(t, hubCloudRunLooksDead(cloud.HubState{State: "failed", Run: run(old)}, now),
		"a terminal run is not swept again")
	require.False(t, hubCloudRunLooksDead(cloud.HubState{State: "starting"}, now),
		"a state without a run is left alone")
}
