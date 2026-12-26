package cloud

import (
	"context"
	"errors"
	"strings"
)

// These are the plain words a person sees when a cloud action cannot run.
// Keep the same sentence on every Star surface so a new account never has
// to guess what happened or where to go next.
const (
	// NoCreditsMessage tells a zero-credit account what is wrong and where
	// to add credits. Billing itself is not changed here.
	NoCreditsMessage = "Your GenLabs account has no credits. Add credits at https://app.genlabs.dev/profile to run Star in the cloud."

	// NetworkErrorMessage is used when Star cannot reach the GenLabs API.
	NetworkErrorMessage = "Could not reach the GenLabs API. Check your connection and try again."

	// RunFailedMessage is the short status for a cloud run that failed.
	RunFailedMessage = "The run failed. Send the prompt again to try."

	// RunStoppedMessage is the short status for a cloud run stopped by a person.
	RunStoppedMessage = "The run stopped."
)

// NoCreditsText reports whether an error or transcript text is the account
// telling the cloud machine that it has no credits.
func NoCreditsText(text string) bool {
	low := strings.ToLower(text)
	for _, needle := range []string{
		"insufficient_credits",
		"payment required",
		"no credits",
		"out of credits",
		"not enough credits",
		"credit balance",
		"credits exhausted",
		"insufficient credits",
		"weekly allowance",
		"allowance is used up",
	} {
		if strings.Contains(low, needle) {
			return true
		}
	}
	// A raw HTTP 402 from the model gateway or hub. Require a word about
	// money or the gateway path so a random number 402 in an error is safe.
	if strings.Contains(low, "402") &&
		(strings.Contains(low, "credit") || strings.Contains(low, "payment") || strings.Contains(low, "chat/completions")) {
		return true
	}
	return false
}

// NormalizeAgentText turns raw cloud-machine errors stored in a thread into
// plain words for a person. Unknown text is returned unchanged.
func NormalizeAgentText(text string) string {
	trimmed := strings.TrimSpace(text)
	if trimmed == "" {
		return text
	}
	if NoCreditsText(trimmed) {
		return NoCreditsMessage
	}
	low := strings.ToLower(trimmed)
	if strings.Contains(low, "cloud run never connected") {
		return "The GenLabs cloud machine did not start. Send the prompt again to retry."
	}
	if strings.Contains(low, "[orb] setup failed") ||
		strings.Contains(low, "could not clone the repository") ||
		strings.Contains(low, "the setup script failed") {
		return "The cloud machine could not prepare the repository. Check that the repository exists and try again."
	}
	if strings.HasPrefix(low, "[cloud agent error:") {
		return "The cloud agent stopped with an error. Send the prompt again to retry."
	}
	return text
}

// PlainError returns the plain sentence a person should see for err. It keeps
// the original error text for errors that are not one of the known states.
func PlainError(err error) string {
	if err == nil {
		return ""
	}
	text := err.Error()
	if NoCreditsText(text) {
		return NoCreditsMessage
	}
	low := strings.ToLower(text)
	if errors.Is(err, context.DeadlineExceeded) || errors.Is(err, context.Canceled) {
		return NetworkErrorMessage
	}
	for _, needle := range []string{
		"hub request failed",
		"no such host",
		"connection refused",
		"network is unreachable",
		"i/o timeout",
		"dial tcp",
		"tls handshake",
		"connection reset",
		"client.timeout",
		"server misbehaving",
		"temporary failure in name resolution",
	} {
		if strings.Contains(low, needle) {
			return NetworkErrorMessage
		}
	}
	if strings.Contains(low, ": eof") || strings.HasSuffix(low, "eof") {
		return NetworkErrorMessage
	}
	return text
}
