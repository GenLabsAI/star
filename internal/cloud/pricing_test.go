package cloud

import (
	"encoding/json"
	"os"
	"testing"

	"github.com/stretchr/testify/require"
)

// TestUsageCostFromRecordedPromptResult runs the cost code over a sample
// cloud prompt result. The payload has the shape Star reads from the ACP
// prompt result, but it is not a capture: the live bridge sends only a stop
// reason today, so nothing this test prints came from a real cloud turn.
func TestUsageCostFromRecordedPromptResult(t *testing.T) {
	t.Parallel()

	data, err := os.ReadFile("testdata/cloud-prompt-result-usage.json")
	require.NoError(t, err)

	var result map[string]any
	require.NoError(t, json.Unmarshal(data, &result))

	usage := usageFromResult(result)
	require.Equal(t, Usage{
		InputTokens:       120_000,
		OutputTokens:      30_000,
		CacheReadTokens:   400_000,
		CacheCreateTokens: 50_000,
	}, usage)

	// The published Deca 2.6 Mini prices, per million tokens.
	pricing := Pricing{Input: 0.2, Output: 1.0, CacheRead: 0.05, CacheCreate: 0.2}
	cost := pricing.Cost(usage)

	require.InDelta(t, 0.084, cost, 1e-9)
	t.Logf("simulated cloud usage: input=%d output=%d cacheRead=%d cacheCreate=%d cost=$%.6f",
		usage.InputTokens, usage.OutputTokens, usage.CacheReadTokens,
		usage.CacheCreateTokens, cost)
}

// TestUsageReadsOpenAIStyleCacheDetails covers a reply that passes the
// gateway's usage object through unchanged.
func TestUsageReadsOpenAIStyleCacheDetails(t *testing.T) {
	t.Parallel()

	usage := usageFromResult(map[string]any{
		"usage": map[string]any{
			"prompt_tokens":         float64(1000),
			"completion_tokens":     float64(200),
			"prompt_tokens_details": map[string]any{"cached_tokens": float64(800)},
		},
	})

	require.Equal(t, Usage{
		InputTokens:     1000,
		OutputTokens:    200,
		CacheReadTokens: 800,
	}, usage)
}

// TestCloudPriceOfProductionTurn prices the usage a real production cloud
// turn returned: {"stopReason":"end_turn","usage":{"inputTokens":1431,
// "outputTokens":7,"totalTokens":1438}}. It is a recorded reply, not a
// fresh cloud turn.
func TestCloudPriceOfProductionTurn(t *testing.T) {
	t.Parallel()

	var result map[string]any
	require.NoError(t, json.Unmarshal([]byte(`{"stopReason":"end_turn","usage":{"inputTokens":1431,"outputTokens":7,"totalTokens":1438}}`), &result))
	usage := usageFromResult(result)
	pricing := Pricing{Input: 0.2, Output: 1.0, CacheRead: 0.05}
	cost := pricing.Cost(usage)

	t.Logf("recorded cloud turn: input=%d output=%d cost=$%.7f", usage.InputTokens, usage.OutputTokens, cost)
	require.InDelta(t, 0.0002932, cost, 1e-12)
}

// TestCostPricesCachedReadsOnce prices the real production reply shape: a
// cached read is not part of inputTokens, so it is counted once, at the
// cache-read rate, the way usageCost prices a local turn.
func TestCostPricesCachedReadsOnce(t *testing.T) {
	t.Parallel()

	usage := usageFromResult(map[string]any{
		"stopReason": "end_turn",
		"usage": map[string]any{
			"inputTokens":      float64(1431),
			"outputTokens":     float64(7),
			"totalTokens":      float64(1438),
			"cachedReadTokens": float64(1000),
		},
	})
	require.Equal(t, Usage{InputTokens: 1431, OutputTokens: 7, CacheReadTokens: 1000}, usage)

	// The gateway's published Deca 2.6 Mini prices, per million tokens.
	pricing := Pricing{Input: 0.2, Output: 1.0, CacheRead: 0.05}
	// 1431 × 0.20/1M + 7 × 1.00/1M + 1000 × 0.05/1M.
	require.InDelta(t, 0.0003432, pricing.Cost(usage), 1e-12)

	// Without the cache bucket the same reply prices lower; the cache read
	// must add its own tokens exactly once.
	replyOnly := Usage{InputTokens: 1431, OutputTokens: 7}
	require.InDelta(t, 0.0002932, pricing.Cost(replyOnly), 1e-12)
	require.Greater(t, pricing.Cost(usage), pricing.Cost(replyOnly))
}

// TestCostPricesEveryBucket keeps the cloud sum equal to the local one: the
// same tokens and prices must give the same dollars as usageCost in
// internal/agent/agent.go.
func TestCostPricesEveryBucket(t *testing.T) {
	t.Parallel()

	pricing := Pricing{Input: 3, Output: 15, CacheRead: 0.3, CacheCreate: 3.75}
	usage := Usage{
		InputTokens:       1200,
		OutputTokens:      300,
		CacheReadTokens:   4000,
		CacheCreateTokens: 500,
	}

	// 0.0036 + 0.0045 + 0.0012 + 0.001875, the same arithmetic a local
	// turn makes on these numbers.
	require.InDelta(t, 0.011175, pricing.Cost(usage), 1e-12)
	require.False(t, usage.Empty())
}
