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
	return withStartDir(setup) + "\n" + block
}

// WithHandoffResume appends the return-snapshot step to the resume hook,
// which every wake-up runs before the model step. The snapshot it takes is
// the tree the previous turn left, so the laptop can bring that tree back
// without asking the model to run anything. It is best-effort and never
// fails the turn.
func WithHandoffResume(ref handoff.CloudRef, resume, repoName string) string {
	block := handoff.SnapshotBlock(ref, repoName)
	if strings.TrimSpace(resume) == "" {
		return "#!/bin/sh\nset -eu\nstar_handoff_start=$PWD\n" + block
	}
	return withStartDir(resume) + "\n" + block
}

// withStartDir makes sure the script captures the agent's start directory
// before its own commands can `cd`.
func withStartDir(script string) string {
	script = strings.TrimRight(script, "\n")
	if strings.HasPrefix(script, "#!") {
		if newline := strings.IndexByte(script, '\n'); newline >= 0 {
			return script[:newline+1] + "star_handoff_start=$PWD\n" + script[newline+1:]
		}
	}
	return "star_handoff_start=$PWD\n" + script
}
