package app

import (
	"context"
	"errors"
	"fmt"
	"strings"

	"charm.land/fantasy"
	"github.com/charmbracelet/crush/internal/review"
)

// Review runs a read-only code review with the configured main model.
//
// It is a single request with no tools: the reviewer sees only the target
// the source collector read, so it cannot wander the repository or change
// anything. Credentials and model selection are resolved per call, the same
// way memory extraction does it, so changing the model mid-session changes
// the reviewer too.
func (app *App) Review(ctx context.Context, req review.Request) (review.Result, error) {
	reviewer := &review.Reviewer{
		Source:   review.GitSource{Dir: app.config.WorkingDir()},
		Complete: app.reviewComplete,
	}
	return reviewer.Run(ctx, req)
}

// reviewComplete asks the main model one question. A provider refusal is
// reported as review.ErrRefused so the UI can say "the model refused"
// instead of showing a parse error.
func (app *App) reviewComplete(ctx context.Context, system, prompt string) (string, error) {
	coordinator := app.AgentCoordinator
	if coordinator == nil {
		return "", errors.New("agent not initialized")
	}
	model := coordinator.Model()
	if model.Model == nil {
		return "", errors.New("no model configured")
	}

	oneShot := fantasy.NewAgent(
		model.Model,
		fantasy.WithSystemPrompt(system),
		fantasy.WithMaxOutputTokens(4000),
		fantasy.WithUserAgent("star-review"),
	)
	resp, err := oneShot.Stream(ctx, fantasy.AgentStreamCall{Prompt: prompt})
	if err != nil {
		if isReviewRefusal(err) {
			return "", review.ErrRefused
		}
		return "", fmt.Errorf("review request failed: %w", err)
	}
	if resp.Response.FinishReason == fantasy.FinishReasonContentFilter {
		return "", review.ErrRefused
	}

	text := resp.Response.Content.Text()
	if strings.TrimSpace(text) == "" {
		return "", fmt.Errorf("%w: the model returned an empty reply", review.ErrUnparseable)
	}
	return text, nil
}

// isReviewRefusal recognises the provider errors that mean the safety
// classifier stopped the reply, which fantasy surfaces as a provider error
// rather than a normal response.
func isReviewRefusal(err error) bool {
	if errors.Is(err, context.Canceled) || errors.Is(err, context.DeadlineExceeded) {
		return false
	}
	msg := strings.ToLower(err.Error())
	return strings.Contains(msg, "refus") || strings.Contains(msg, "safety classifier") ||
		strings.Contains(msg, "content filter")
}
