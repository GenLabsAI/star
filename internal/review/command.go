package review

import (
	"strings"
)

// Command is a slash command recognised in the chat input. The TUI palette
// uses the same parser so the two ways in cannot disagree.
type Command struct {
	Mode   Mode
	Target Target
}

// ParseCommand recognises "/review" and "/security-review", with an optional
// target argument:
//
//	/review                   uncommitted changes
//	/review internal/review   one path
//	/review main..HEAD        a commit range
//
// It returns false for anything else, including "/reviewer", so ordinary
// prompts that merely start with the word are not captured.
func ParseCommand(input string) (Command, bool) {
	fields := strings.Fields(strings.TrimSpace(input))
	if len(fields) == 0 {
		return Command{}, false
	}

	var mode Mode
	switch fields[0] {
	case "/review":
		mode = ModeReview
	case "/security-review":
		mode = ModeSecurity
	default:
		return Command{}, false
	}

	cmd := Command{Mode: mode, Target: Uncommitted()}
	if len(fields) == 1 {
		return cmd, true
	}

	arg := strings.Join(fields[1:], " ")
	if base, head, ok := strings.Cut(arg, ".."); ok && base != "" && head != "" {
		cmd.Target = Range(base, head)
		return cmd, true
	}
	cmd.Target = Path(arg)
	return cmd, true
}

// FixPrompt is the task handed to the main agent when the user hands a
// finding back. It names the exact location, the problem and the suggested
// fix, and asks the agent to verify the fix rather than trust the reviewer.
func FixPrompt(f Finding) string {
	var b strings.Builder
	b.WriteString("Fix this code review finding, then check the fix.\n\n")
	b.WriteString("Location: ")
	b.WriteString(f.String())
	b.WriteString("\nSeverity: ")
	b.WriteString(string(f.Severity))
	b.WriteString("\nProblem: ")
	b.WriteString(f.Message)
	if strings.TrimSpace(f.Fix) != "" {
		b.WriteString("\nSuggested fix: ")
		b.WriteString(strings.TrimSpace(f.Fix))
	}
	b.WriteString("\n\nRead the code at that location first. The reviewer can be wrong: if the finding does not hold, say so and explain why instead of changing the code. If it does hold, make the smallest fix and run the nearest test or build that covers it.")
	return b.String()
}
