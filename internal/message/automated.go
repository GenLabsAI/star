package message

import "context"

type automatedPromptKey struct{}

// WithAutomatedPrompt marks a prompt that an automated system sent, such as a
// scheduled wakeup or the yeehaw autopilot, instead of one the user typed.
func WithAutomatedPrompt(ctx context.Context) context.Context {
	return context.WithValue(ctx, automatedPromptKey{}, true)
}

// AutomatedPrompt reports whether the caller asked for an automated prompt.
func AutomatedPrompt(ctx context.Context) bool {
	automated, _ := ctx.Value(automatedPromptKey{}).(bool)
	return automated
}
