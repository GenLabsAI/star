package cloud

import (
	"context"
	"encoding/json"
	"net/http"
	"strconv"
	"strings"
)

// Usage is what one cloud turn consumed, as reported by the ACP prompt
// result. InputTokens is the last step's prompt size (the context that was
// actually sent), OutputTokens is the turn's total generation: the same
// shape a local turn records in the sidebar.
type Usage struct {
	InputTokens  int64
	OutputTokens int64
}

func (u Usage) Empty() bool {
	return u.InputTokens == 0 && u.OutputTokens == 0
}

// Pricing is USD per million tokens, matching both catwalk's model config
// and the pricing block OpenAI-compatible gateways publish.
type Pricing struct {
	Input       float64
	Output      float64
	CacheRead   float64
	CacheCreate float64
}

func (p Pricing) Empty() bool {
	return p.Input == 0 && p.Output == 0 && p.CacheRead == 0 && p.CacheCreate == 0
}

func (p Pricing) Cost(u Usage) float64 {
	return p.Input/1e6*float64(u.InputTokens) + p.Output/1e6*float64(u.OutputTokens)
}

// ModelPricing looks up a model's published price on an OpenAI-compatible
// gateway (Deca's /models carries a pricing block per million tokens). It is
// best-effort and cached: a gateway without prices simply yields no pricing,
// and the meter shows tokens without inventing dollars.
func (c *Client) ModelPricing(ctx context.Context, baseURL, apiKey, model string) (Pricing, bool) {
	baseURL = strings.TrimRight(baseURL, "/")
	if baseURL == "" || model == "" {
		return Pricing{}, false
	}
	cacheKey := baseURL + "\x00" + model
	c.pricingMu.Lock()
	if c.pricing != nil {
		if p, ok := c.pricing[cacheKey]; ok {
			c.pricingMu.Unlock()
			return p, !p.Empty()
		}
	}
	c.pricingMu.Unlock()

	pricing, found := c.fetchModelPricing(ctx, baseURL, apiKey, model)
	c.pricingMu.Lock()
	if c.pricing == nil {
		c.pricing = map[string]Pricing{}
	}
	c.pricing[cacheKey] = pricing
	c.pricingMu.Unlock()
	return pricing, found
}

func (c *Client) fetchModelPricing(ctx context.Context, baseURL, apiKey, model string) (Pricing, bool) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, baseURL+"/models", nil)
	if err != nil {
		return Pricing{}, false
	}
	token := apiKey
	if token == "" {
		token = c.userToken
	}
	if token != "" {
		req.Header.Set("Authorization", "Bearer "+token)
	}
	req.Header.Set("User-Agent", "star-cloud-probe")
	resp, err := c.httpClient.Do(req)
	if err != nil {
		return Pricing{}, false
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return Pricing{}, false
	}
	var payload struct {
		Data []struct {
			ID      string         `json:"id"`
			Pricing map[string]any `json:"pricing"`
		} `json:"data"`
	}
	if err := json.NewDecoder(resp.Body).Decode(&payload); err != nil {
		return Pricing{}, false
	}
	for _, m := range payload.Data {
		if m.ID != model || len(m.Pricing) == 0 {
			continue
		}
		p := Pricing{
			Input:       priceField(m.Pricing, "prompt", "input"),
			Output:      priceField(m.Pricing, "completion", "output"),
			CacheRead:   priceField(m.Pricing, "input_cache_read", "cache_read"),
			CacheCreate: priceField(m.Pricing, "input_cache_write", "cache_write"),
		}
		return p, !p.Empty()
	}
	return Pricing{}, false
}

func priceField(pricing map[string]any, keys ...string) float64 {
	for _, key := range keys {
		raw, ok := pricing[key]
		if !ok {
			continue
		}
		switch v := raw.(type) {
		case float64:
			return v
		case string:
			if f, err := strconv.ParseFloat(v, 64); err == nil {
				return f
			}
		}
	}
	return 0
}

// usageFromResult reads the ACP prompt result's usage block, accepting both
// the protocol's camelCase names and the gateway's snake_case passthrough.
func usageFromResult(result any) Usage {
	m, ok := result.(map[string]any)
	if !ok {
		return Usage{}
	}
	u, ok := m["usage"].(map[string]any)
	if !ok {
		return Usage{}
	}
	num := func(keys ...string) int64 {
		for _, key := range keys {
			raw, ok := u[key]
			if !ok {
				continue
			}
			switch v := raw.(type) {
			case float64:
				return int64(v)
			case json.Number:
				n, _ := v.Int64()
				return n
			case string:
				n, _ := strconv.ParseInt(v, 10, 64)
				return n
			}
		}
		return 0
	}
	return Usage{
		InputTokens:  num("inputTokens", "prompt_tokens", "promptTokens"),
		OutputTokens: num("outputTokens", "completion_tokens", "completionTokens"),
	}
}
