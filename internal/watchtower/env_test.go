package watchtower

import (
	"os"
	"testing"
)

func TestMain(m *testing.M) {
	// The service builds its account and hub clients from the environment
	// when it is constructed. Tests use a fake account and, when needed, a
	// local fake hub, so keep real credentials out of the test binary.
	_ = os.Unsetenv("DECA_API_KEY")
	_ = os.Unsetenv("DECA_SESSION_ID")
	_ = os.Unsetenv("DECA_AGENT_API_BASE_URL")
	_ = os.Unsetenv("DECA_AGENT_WORKER_TOKEN")
	_ = os.Unsetenv("CRUSH_GLOBAL_CONFIG")
	_ = os.Unsetenv("CRUSH_GLOBAL_DATA")
	os.Exit(m.Run())
}
