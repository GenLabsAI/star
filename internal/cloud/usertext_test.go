package cloud

import (
	"errors"
	"net/http"
	"testing"

	"github.com/stretchr/testify/require"
)

func TestNoCreditsTextMapsRawAgentErrors(t *testing.T) {
	raw := "[cloud agent error: HTTPError: 402 Client Error: Payment Required for url: https://api.genlabs.dev/deca/v1/chat/completions]"
	require.True(t, NoCreditsText(raw))
	require.Equal(t, NoCreditsMessage, NormalizeAgentText(raw))
	require.Contains(t, NoCreditsMessage, "no credits")
	require.Contains(t, NoCreditsMessage, "https://app.genlabs.dev/profile")

	require.True(t, NoCreditsText(`{"code":"insufficient_credits"}`))
	require.Equal(t, NoCreditsMessage, NormalizeAgentText("Your weekly allowance is used up."))
}

func TestNormalizeAgentTextLeavesNormalAnswersAlone(t *testing.T) {
	require.Equal(t, "READY", NormalizeAgentText("READY"))
	require.Equal(t, "The answer is 402.", NormalizeAgentText("The answer is 402."))
}

func TestNormalizeAgentTextExplainsSetupFailures(t *testing.T) {
	raw := "\n[orb] setup FAILED:\nCloning into '/home/decaagent/work/star'...\nfatal: unable to access 'https://github.com/genlabsai/star/': Failed to connect to github.com port 443"
	require.Equal(t, "The cloud machine could not prepare the repository. Check that the repository exists and try again.", NormalizeAgentText(raw))
	require.Equal(t, "The GenLabs cloud machine did not start. Send the prompt again to retry.", NormalizeAgentText("Cloud run failed: Cloud run never connected."))
	require.Equal(t, "The cloud agent stopped with an error. Send the prompt again to retry.", NormalizeAgentText("[cloud agent error: something else]"))
}

func TestPlainErrorMapsNetworkAndCredits(t *testing.T) {
	require.Equal(t, NetworkErrorMessage, PlainError(errors.New(`Hub request failed: Get "https://api.genlabs.dev/deca/v1/threads": dial tcp: lookup api.genlabs.dev: no such host`)))
	require.Equal(t, NoCreditsMessage, PlainError(errors.New("HTTP 402: Payment Required")))
	require.Equal(t, "some other error", PlainError(errors.New("some other error")))
}

func TestHubHTTPError402IsNoCredits(t *testing.T) {
	err := &HubHTTPError{Status: http.StatusPaymentRequired, Body: `{"error":"Forbidden"}`}
	require.Equal(t, NoCreditsMessage, err.Error())
}
