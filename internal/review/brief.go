package review

import (
	"fmt"
	"strings"

	"github.com/charmbracelet/crush/internal/changes"
)

// MaxDiffBytes bounds the diff carried in a brief. The diff is a map, not
// the review: the agent is told to read the files and their callers for
// the context a hunk cannot show.
const MaxDiffBytes = 240_000

// Input is everything the brief is built from. It is plain data so the
// brief can be built and tested without git, an agent, or a terminal.
type Input struct {
	// Kind selects the review's focus.
	Kind Kind
	// Root is the repository root, for context in the brief.
	Root string
	// Branch is the checked-out branch, when known.
	Branch string
	// Files lists the changed paths.
	Files []changes.File
	// Diff is the working-tree diff against HEAD.
	Diff string
	// Verify is a one-line verification summary, empty when the project
	// has never been verified.
	Verify string
}

// Brief renders the user prompt for the review agent. It gives the agent a
// starting map, not an answer: the changed files and diff are inputs to an
// investigation that must read the code around them.
func Brief(in Input) string {
	var b strings.Builder

	fmt.Fprintf(&b, "Review the uncommitted change in this repository with tools, not by reading the diff alone.\n\n")
	if in.Kind == Security {
		b.WriteString("Focus: security. Look for injection, path traversal, unsafe deserialization, secret or credential exposure, missing authorization, unsafe temp files, command construction, and error paths that fail open. Ignore style and naming.\n")
	} else {
		b.WriteString("Focus: correctness. Look for bugs, broken edge cases, swallowed errors, data loss, wrong control flow, and regressions in callers. Ignore style and naming.\n")
	}

	b.WriteString("\n<how_to_review>\n")
	b.WriteString("1. Start from the changed files below.\n")
	b.WriteString("2. Open every changed file and read the changed function in full, not just the hunk.\n")
	b.WriteString("3. For each changed function or signature, use grep and glob to find its callers and read them. A change can look correct where it is written and still break a caller: a changed limit, a new nil return, a removed side effect, or a different error path only shows up there.\n")
	b.WriteString("4. Read the tests that cover the change and check that they still test what they claim.\n")
	b.WriteString("5. Report only problems this change introduces or leaves unfixed. Do not summarise the diff or praise the code.\n")
	b.WriteString("</how_to_review>\n")

	if in.Root != "" || in.Branch != "" {
		b.WriteString("\nRepository: ")
		if in.Root != "" {
			b.WriteString(in.Root)
		}
		if in.Branch != "" {
			fmt.Fprintf(&b, " (branch %s)", in.Branch)
		}
		b.WriteString("\n")
	}

	b.WriteString("\nChanged files:\n")
	if len(in.Files) == 0 {
		b.WriteString("(none)\n")
	} else {
		for _, f := range in.Files {
			if f.Original != "" {
				fmt.Fprintf(&b, "- %s (from %s)\n", f.Path, f.Original)
				continue
			}
			fmt.Fprintf(&b, "- %s\n", f.Path)
		}
	}

	if in.Verify != "" {
		fmt.Fprintf(&b, "\nVerification: %s\n", in.Verify)
	}

	b.WriteString("\nDiff (a starting map; read the files for context):\n")
	diff := strings.TrimRight(in.Diff, "\n")
	if diff == "" {
		b.WriteString("(no tracked diff; untracked files are listed above and can be read directly)\n")
	} else if len(diff) > MaxDiffBytes {
		fmt.Fprintf(&b, "%s\n\n[diff truncated at %d bytes; read the files for the rest]\n",
			diff[:MaxDiffBytes], MaxDiffBytes)
	} else {
		b.WriteString(diff)
		b.WriteString("\n")
	}

	b.WriteString("\n<live_output>\n")
	b.WriteString("Report findings while you work, not at the end. The moment you confirm a problem, print exactly one line in this shape and then continue investigating:\n\n")
	b.WriteString(FindingPrefix + ` {"severity":"major","title":"Short imperative summary","file":"relative/path.go","line":123,"detail":"What is wrong and under what conditions.","suggestion":"The smallest fix."}` + "\n\n")
	b.WriteString("Rules for each line:\n")
	b.WriteString("- severity is one of blocker, major, minor, nit.\n")
	b.WriteString("- file is relative to the repository root and line is in the new file.\n")
	b.WriteString("- title is short and stable.\n")
	b.WriteString("- one finding per line; never batch several findings into one line.\n")
	b.WriteString("- keep the JSON on a single line.\n\n")
	b.WriteString("Print the lines as you find each problem. Do not wait until the end to write them all. Do not wrap the lines in a code fence.\n\n")
	b.WriteString("When you have checked every changed file and its callers, print exactly this final line:\n" + DoneMarker + "\n")
	b.WriteString("Print nothing after " + DoneMarker + ". If there is nothing to report, print " + DoneMarker + " alone.\n")
	b.WriteString("</live_output>")
	return b.String()
}
