package cloud

// Hub ACP turns translate the live ACP frames a hub SSE stream carries
// into the same message-store writes the relay runner makes. The normal
// chat view renders those writes exactly like a local run, so a cloud
// thread opened from the account hub streams text, tool calls, tool
// output, and finish markers through the normal pipeline.

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"

	"github.com/charmbracelet/crush/internal/message"
)

// HubACPTurn is one session's translator for hub ACP frames.
type HubACPTurn struct {
	turn *cloudTurn
}

// NewHubACPTurn builds a translator that writes into msgs for sessionID.
func NewHubACPTurn(msgs message.Service, sessionID, model, provider string) *HubACPTurn {
	return &HubACPTurn{
		turn: newCloudTurn(msgs, sessionID, RunOptions{
			DisplayModel:    model,
			DisplayProvider: provider,
		}),
	}
}

// ApplyFrame applies one ACP stream data frame. It reports done when the
// frame is the prompt response that ends the turn, and an error when the
// prompt response carried one.
func (h *HubACPTurn) ApplyFrame(data json.RawMessage) (bool, error) {
	if h == nil || h.turn == nil || len(data) == 0 {
		return false, nil
	}
	var msg rpcMsg
	if err := json.Unmarshal(data, &msg); err != nil {
		return false, nil
	}
	if model, provider := frameModelMeta(data); model != "" || provider != "" {
		h.setModel(model, provider)
	}
	switch {
	case msg.Method == "session/update":
		if err := h.turn.apply(msg); err != nil {
			return false, err
		}
		return false, nil
	case msg.Method == "" && fmt.Sprint(msg.ID) == fmt.Sprint(promptResultID):
		if msg.Error != nil {
			return true, errors.New(NormalizeAgentText(fmt.Sprintf("Cloud prompt failed: %v", msg.Error)))
		}
		return true, nil
	}
	return false, nil
}

// setModel records the model a cloud frame named so the assistant step
// shows it. An open assistant message is updated too, because the model
// frame can arrive after the first text chunk.
func (h *HubACPTurn) setModel(model, provider string) {
	t := h.turn
	if model != "" {
		t.opts.DisplayModel = model
	}
	if provider != "" {
		t.opts.DisplayProvider = provider
	}
	if t.assistant == nil {
		return
	}
	if model != "" {
		t.assistant.Model = model
	}
	if provider != "" {
		t.assistant.Provider = provider
	}
	_ = t.msgs.Update(context.Background(), *t.assistant)
}

// frameModelMeta reads a model and provider name from a cloud frame when
// it carries one. The hub has used both top-level fields and ACP metadata;
// unknown shapes simply return empty so the footer omits the model part.
func frameModelMeta(data json.RawMessage) (model, provider string) {
	var root map[string]any
	if json.Unmarshal(data, &root) != nil {
		return "", ""
	}
	probes := []map[string]any{root}
	addProbe := func(m map[string]any) {
		probes = append(probes, m)
		for _, key := range []string{"_meta", "meta", "models", "run", "thread"} {
			if nested, ok := m[key].(map[string]any); ok {
				probes = append(probes, nested)
			}
		}
	}
	for _, key := range []string{"params", "result"} {
		if nested, ok := root[key].(map[string]any); ok {
			addProbe(nested)
			if update, ok := nested["update"].(map[string]any); ok {
				addProbe(update)
			}
		}
	}
	for _, probe := range probes {
		if model == "" {
			model = frameFirstString(probe, "model", "model_name", "modelName", "current_model", "currentModel", "current_model_id", "currentModelId", "currentModelID")
		}
		if provider == "" {
			provider = frameFirstString(probe, "provider", "provider_name", "providerName", "provider_id", "providerId")
		}
		if model == "" {
			if models, ok := probe["models"].(map[string]any); ok {
				model = frameFirstString(models, "currentModelId", "current_model_id", "currentModel", "current_model", "model", "name")
			}
		}
	}
	// ACP model ids may be "provider:model"; split the provider when the
	// frame did not name one separately.
	if provider == "" {
		if left, right, ok := strings.Cut(model, ":"); ok && left != "" && right != "" {
			provider, model = left, right
		}
	}
	return strings.TrimSpace(model), strings.TrimSpace(provider)
}

func frameFirstString(m map[string]any, keys ...string) string {
	for _, key := range keys {
		if s, ok := m[key].(string); ok && strings.TrimSpace(s) != "" {
			return strings.TrimSpace(s)
		}
	}
	return ""
}

// Finish closes the open assistant message with the turn's final state.
func (h *HubACPTurn) Finish(reason message.FinishReason, detail string) {
	if h == nil || h.turn == nil {
		return
	}
	h.turn.finish(reason, detail)
}
