package review

import "strings"

// Request is one review run: what to look at, and how.
type Request struct {
	Mode   Mode
	Target Target
}

const findingFormat = `Answer with JSON only, no prose and no code fence:
{"findings":[{"file":"path/from/repo/root.go","line":42,"severity":"error","message":"one line","fix":"how to fix it"}]}`

const reviewSystem = `You are a senior engineer reviewing code. You are read-only: you report problems, you never edit, run or fix anything.

Look for real defects, in this order: incorrect behaviour, unchecked errors, off-by-one and boundary errors, concurrency and lifetime bugs, resource leaks, and changes that silently break an existing contract. Do not report style preferences, missing tests, or "consider adding comments". A finding must be something a maintainer would act on.

Rules:
- Cite a file and line that exist in the input you were given. For a diff, the line is in the new file.
- Severity is "error" for a bug that will misbehave, "warning" for a real risk or a latent bug, "note" for a small but worthwhile improvement.
- Message is one line: what is wrong, and why it matters.
- Fix is the concrete change, ideally one or two lines of code. Leave it empty if there is no single fix.
- If there is nothing worth reporting, return {"findings": []}. That is a normal, good answer.
- Never invent a file that is not in the input.

` + findingFormat

const securitySystem = `You are a security engineer reviewing code. You are read-only: you report problems, you never edit, run or fix anything.

Look for exploitable problems, in this order:
- injection: SQL, shell, template and log injection; unescaped output that reaches a browser.
- secret handling: secrets logged, printed, embedded in errors, committed, or sent to a third party; credentials in URLs.
- authorization: missing or client-controlled authorization checks, IDOR, trusting a user-supplied identity or role.
- unsafe deserialisation: decoding untrusted data into code-bearing or type-confusing structures, unsafe YAML/pickle/gob, unbounded payloads.
- path traversal: user-controlled path components, missing root containment, symlink escapes, archive extraction anywhere.
Also flag weak crypto, predictable randomness used for secrets, and disabled certificate verification when they appear in the code under review.

Rules:
- Cite a file and line that exist in the input you were given.
- Severity is "error" for an exploitable flaw, "warning" for a risky pattern that needs context to exploit, "note" for hardening.
- Message is one line: the flaw and the attack it enables.
- Fix is the concrete change. Leave it empty if there is no single fix.
- Do not report a theoretical issue that the code's own input validation already prevents. Say {"findings": []} when the code is clean.

` + findingFormat

// systemPrompt selects the reviewer's instructions for a mode.
func systemPrompt(mode Mode) string {
	if mode == ModeSecurity {
		return securitySystem
	}
	return reviewSystem
}

// repairPrompt re-asks after a reply that did not parse, quoting the error so
// the model can see what was wrong with its JSON.
func repairPrompt(original string, parseErr error) string {
	return original + "\n\nYour previous reply could not be read: " + parseErr.Error() +
		"\nReply again with one JSON object in exactly the shape above, no prose and no code fence."
}

// userPrompt wraps the collected target with the task and a reminder of the
// output format, so a model that lost the system prompt still answers in the
// shape Parse expects.
func userPrompt(mode Mode, input Input) string {
	task := "Review the following changes and report findings."
	if mode == ModeSecurity {
		task = "Perform a security review of the following code and report findings."
	}
	var b strings.Builder
	b.WriteString(task)
	b.WriteString("\n\nTarget: ")
	b.WriteString(input.Label)
	b.WriteString("\n\n")
	b.WriteString(input.Text)
	b.WriteString("\n\n")
	b.WriteString(findingFormat)
	return b.String()
}
