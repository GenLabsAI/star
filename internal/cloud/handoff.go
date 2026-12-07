package cloud

import (
	"strings"

	"github.com/charmbracelet/crush/internal/handoff"
)

// WithHandoff appends the fetch-and-apply step to a cloud setup script. The
// harness runs the setup script before the first model step, so the agent's
// first command already sees the session's dirty tree. The step is
// idempotent: a warm orb whose tree was already applied is left alone.
//
// repoName is the checkout directory the generated bootstrap uses; branch is
// the source branch to re-create on the cloud side (empty leaves the checkout
// detached at the base commit).
func WithHandoff(ref handoff.CloudRef, setup, repoName, branch string) string {
	block := handoff.ApplySetupBlock(ref, repoName, branch)
	if strings.TrimSpace(setup) == "" {
		return "#!/bin/sh\nset -eu\nstar_handoff_start=$PWD\n" + block
	}
	// Capture the agent's start directory before the project's setup
	// script `cd`s anywhere, then append the block. Inserting one
	// assignment after the shebang leaves the original script intact.
	setup = strings.TrimRight(setup, "\n")
	if strings.HasPrefix(setup, "#!") {
		if newline := strings.IndexByte(setup, '\n'); newline >= 0 {
			return setup[:newline+1] + "star_handoff_start=$PWD\n" + setup[newline+1:] + "\n" + block
		}
	}
	return "star_handoff_start=$PWD\n" + setup + "\n" + block
}
