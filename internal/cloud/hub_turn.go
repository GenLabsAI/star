package cloud

// Hub ACP turns translate the live ACP frames a hub SSE stream carries
// into the same message-store writes the relay runner makes. The normal
// chat view renders those writes exactly like a local run, so a cloud
// thread opened from the account hub streams text, tool calls, tool
// output, and finish markers through the normal pipeline.

import (
	"encoding/json"
	"fmt"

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
	switch {
	case msg.Method == "session/update":
		if err := h.turn.apply(msg); err != nil {
			return false, err
		}
		return false, nil
	case msg.Method == "" && fmt.Sprint(msg.ID) == fmt.Sprint(promptResultID):
		if msg.Error != nil {
			return true, fmt.Errorf("Cloud prompt failed: %v", msg.Error)
		}
		return true, nil
	}
	return false, nil
}

// Finish closes the open assistant message with the turn's final state.
func (h *HubACPTurn) Finish(reason message.FinishReason, detail string) {
	if h == nil || h.turn == nil {
		return
	}
	h.turn.finish(reason, detail)
}
