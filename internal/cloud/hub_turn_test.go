package cloud

import (
	"encoding/json"
	"testing"

	"github.com/stretchr/testify/require"
)

// A cloud run frame that names its model sets it on the assistant step,
// whether the name sits at the top level or in ACP metadata.
func TestHubACPTurnUsesFrameModel(t *testing.T) {
	t.Parallel()

	t.Run("top level", func(t *testing.T) {
		t.Parallel()
		msgs := newFakeMessages()
		turn := NewHubACPTurn(msgs, "s1", "", "")
		frame := textChunk(1, "hello")
		frame["model"] = "deca-2.6-mini"
		frame["provider"] = "deca"
		data, err := json.Marshal(frame)
		require.NoError(t, err)
		done, err := turn.ApplyFrame(data)
		require.NoError(t, err)
		require.False(t, done)
		msgs.mu.Lock()
		msg := msgs.byID[msgs.order[0]]
		msgs.mu.Unlock()
		require.Equal(t, "deca-2.6-mini", msg.Model)
		require.Equal(t, "deca", msg.Provider)
	})

	t.Run("acp metadata with provider prefix", func(t *testing.T) {
		t.Parallel()
		msgs := newFakeMessages()
		turn := NewHubACPTurn(msgs, "s1", "", "")
		frame := textChunk(1, "hello")
		params := frame["params"].(map[string]any)
		params["_meta"] = map[string]any{"currentModelId": "deca:deca-2.6-mini"}
		data, err := json.Marshal(frame)
		require.NoError(t, err)
		_, err = turn.ApplyFrame(data)
		require.NoError(t, err)
		msgs.mu.Lock()
		msg := msgs.byID[msgs.order[0]]
		msgs.mu.Unlock()
		require.Equal(t, "deca-2.6-mini", msg.Model)
		require.Equal(t, "deca", msg.Provider)
	})
}
