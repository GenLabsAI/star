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
// The project's own setup runs in a subshell, so a hook that ends in `exit`
// cannot skip the handoff step. That is not a nicety: a stubbed
// `.agents/setup` containing `exit 0` used to end the generated script
// before the apply block, so the cloud machine never held the tree and the
// return trip had nothing to snapshot.
//
// repoName is the checkout directory the generated bootstrap uses; branch is
// the source branch to re-create on the cloud side (empty leaves the checkout
// detached at the base commit).
func WithHandoff(ref handoff.CloudRef, setup, repoName, branch string) string {
	return composeHook(setup, handoff.ApplySetupBlock(ref, repoName, branch))
}

// WithHandoffResume appends the return-snapshot step to the resume hook,
// which every wake-up runs before the model step. The snapshot it takes is
// the tree the previous turn left, so the laptop can bring that tree back
// without asking the model to run anything. It is best-effort and never
// fails the turn.
//
// Like the setup hook, the project's resume script runs in a subshell so it
// cannot exit before the snapshot step runs.
func WithHandoffResume(ref handoff.CloudRef, resume, repoName string) string {
	return composeHook(resume, handoff.SnapshotBlock(ref, repoName))
}

// composeHook renders the hook script the runner executes: the project's own
// hook first, then Star's block.
//
// The project hook is wrapped in a subshell. Its `exit 0` (or a failed
// command under `set -e`) only ends the subshell, so the Star block always
// runs; a failure is reported but does not abort the handoff step, because
// applying the tree and installing the snapshot script matter more than the
// project's bootstrap. The start directory is captured before the project
// hook can `cd` anywhere, which is what both Star blocks locate the checkout
// from.
func composeHook(project, block string) string {
	var b strings.Builder
	b.WriteString("#!/bin/sh\nstar_handoff_start=$PWD\n")
	if body := hookBody(project); body != "" {
		b.WriteString("if (\n")
		b.WriteString(body)
		b.WriteString("\n); then :; else\n")
		b.WriteString("  echo 'Star: the project hook failed; continuing with the handoff step' >&2\n")
		b.WriteString("fi\n")
	}
	b.WriteString(strings.TrimLeft(block, "\n"))
	return b.String()
}

// hookBody strips the shebang from a hook. A script that is only a shebang
// has no body and contributes nothing.
func hookBody(script string) string {
	script = strings.TrimSpace(script)
	if script == "" {
		return ""
	}
	if strings.HasPrefix(script, "#!") {
		newline := strings.IndexByte(script, '\n')
		if newline < 0 {
			return ""
		}
		script = strings.TrimSpace(script[newline+1:])
	}
	return script
}
