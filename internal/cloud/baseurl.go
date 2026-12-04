package cloud

import (
	"os"
	"strings"
)

// DefaultAPIBaseURL is the GenLabs API that serves cloud runs. It is the
// host the sign-in page already validates sessions against, so a machine
// that ran `star login` needs nothing else to start a cloud turn.
const DefaultAPIBaseURL = "https://api.genlabs.dev"

// APIBaseURL is the Agent Jobs API base. DECA_AGENT_API_BASE_URL overrides
// it for staging, a local fake, or a self-hosted relay; otherwise Star uses
// the prod host rather than asking the user for a URL they cannot know.
func APIBaseURL() string {
	if base := strings.TrimSpace(os.Getenv("DECA_AGENT_API_BASE_URL")); base != "" {
		return strings.TrimRight(base, "/")
	}
	return DefaultAPIBaseURL
}
