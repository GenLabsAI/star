package cloud

import (
	"testing"
	"time"
)

// A fresh orb boots, clones and runs the setup hook (which for a handoff
// applies the whole bundle) before it answers initialize. The 45s bound that
// fits a runner we resumed ended the first real cloud turn of a handoff with
// no frames at all, so a cold start has to be given longer.
func TestColdRunnerGetsMoreTimeToInitialize(t *testing.T) {
	if got := initWait(false); got != initTimeout {
		t.Fatalf("warm init wait = %s, want %s", got, initTimeout)
	}
	cold := initWait(true)
	if cold <= initTimeout {
		t.Fatalf("cold init wait = %s, want more than the warm %s", cold, initTimeout)
	}
	if cold < time.Minute {
		t.Fatalf("cold init wait = %s, too short for an orb that has to boot", cold)
	}
}
