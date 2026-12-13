package agent

import (
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"charm.land/catwalk/v3/pkg/catwalk"
	"charm.land/fantasy"
	"charm.land/fantasy/providers/openai"
	"charm.land/fantasy/providers/openaicompat"
	"github.com/stretchr/testify/require"
)

// A gateway sends finish_reason, then the usage chunk, then text, then
// [DONE]. The usage must survive the trailing text, and the trailing text
// must be kept: star reads the stream to the end instead of stopping at
// finish_reason.
func TestStreamedUsageSurvivesTrailingText(t *testing.T) {
	t.Parallel()

	const chunk = `data: {"id":"c","object":"chat.completion.chunk","created":1,"model":"m","choices":[{"index":0,"delta":%s,"finish_reason":%s}]}` + "\n\n"

	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "text/event-stream")
		flusher, _ := w.(http.Flusher)
		fmt.Fprintf(w, chunk, `{"role":"assistant"}`, "null")
		fmt.Fprintf(w, chunk, `{}`, `"stop"`)
		fmt.Fprint(w, `data: {"id":"c","object":"chat.completion.chunk","created":1,"model":"m","choices":[{"index":0,"delta":{}}],"usage":{"prompt_tokens":1431,"completion_tokens":7,"total_tokens":1438,"prompt_tokens_details":{"cached_tokens":400}}}`+"\n\n")
		fmt.Fprintf(w, `data: {"choices":[{"delta":{"content":" late"}}],"id":"c","model":"m"}`+"\n\n")
		fmt.Fprint(w, "data: [DONE]\n\n")
		if flusher != nil {
			flusher.Flush()
		}
	}))
	defer server.Close()

	provider, err := openaicompat.New(
		openaicompat.WithBaseURL(server.URL),
		openaicompat.WithAPIKey("test"),
		openaicompat.WithLanguageModelOptions(
			openai.WithLanguageModelStreamUsageFunc(keepStreamUsage),
		),
	)
	require.NoError(t, err)
	model, err := provider.LanguageModel(context.Background(), "m")
	require.NoError(t, err)

	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	result, err := fantasy.NewAgent(model).Stream(ctx, fantasy.AgentStreamCall{Prompt: "hi"})
	require.NoError(t, err)

	require.Equal(t, int64(1031), result.TotalUsage.InputTokens, "prompt tokens minus the cached read")
	require.Equal(t, int64(7), result.TotalUsage.OutputTokens)
	require.Equal(t, int64(400), result.TotalUsage.CacheReadTokens)
	require.Contains(t, result.Response.Content.Text(), "late", "text after finish_reason and usage is kept")

	// 1031 × 0.20/1M + 7 × 1.00/1M + 400 × 0.05/1M.
	pricing := catwalk.Pricing{Input: 0.2, Output: 1.0, CacheHit: 0.05}
	require.InDelta(t, 0.0002332, usageCost(pricing, result.TotalUsage), 1e-12)
}
