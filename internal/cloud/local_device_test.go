package cloud

import (
	"context"
	"net/http"
	"net/http/httptest"
	"sync"
	"testing"

	"github.com/stretchr/testify/require"
)

// TestHubControlCallsSendDeviceHeader proves prompt, answer, cancel and
// steer carry X-Star-Device-Id when the client has this laptop's device
// id, and that a client without one leaves the header off.
func TestHubControlCallsSendDeviceHeader(t *testing.T) {
	t.Parallel()

	var mu sync.Mutex
	seen := map[string]string{}
	record := func(name, reply string) http.HandlerFunc {
		return func(w http.ResponseWriter, r *http.Request) {
			mu.Lock()
			seen[name] = r.Header.Get(DeviceHeader)
			mu.Unlock()
			w.Header().Set("Content-Type", "application/json")
			_, _ = w.Write([]byte(reply))
		}
	}
	mux := http.NewServeMux()
	mux.HandleFunc("/deca/v1/threads/t1/prompt", record("prompt", `{"ok":true}`))
	mux.HandleFunc("/deca/v1/runs/r1/answer", record("answer", `{"ok":true}`))
	mux.HandleFunc("/deca/v1/threads/t1/cancel", record("cancel", `{"ok":true}`))
	mux.HandleFunc("/deca/v1/threads/t1/steer", record("steer", `{"ok":true}`))
	srv := httptest.NewServer(mux)
	defer srv.Close()

	ctx := context.Background()
	client := NewClient(srv.URL, "test-key", "").WithDeviceID("laptop-device-1")
	_, err := client.HubPrompt(ctx, "t1", "next")
	require.NoError(t, err)
	_, err = client.HubAnswer(ctx, "t1", "r1", map[string]any{"answer": "yes"})
	require.NoError(t, err)
	_, err = client.HubCancel(ctx, "t1")
	require.NoError(t, err)
	_, err = client.HubSteer(ctx, "t1", "hurry")
	require.NoError(t, err)

	mu.Lock()
	for _, name := range []string{"prompt", "answer", "cancel", "steer"} {
		require.Equal(t, "laptop-device-1", seen[name], name)
	}
	mu.Unlock()

	// A cloud run has no device id, so its control calls send no header.
	plain := NewClient(srv.URL, "test-key", "")
	_, err = plain.HubPrompt(ctx, "t1", "next")
	require.NoError(t, err)
	mu.Lock()
	defer mu.Unlock()
	require.Empty(t, seen["prompt"], "a client with no device id sends no header")
}
