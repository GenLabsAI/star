package cloud

import (
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"sync"
	"testing"

	"github.com/stretchr/testify/require"
)

// A browser the cloud agent drives listens on a debugging port, and the
// publisher publishes it like any other listener. The thread must not
// offer that link, and the URL must stop working.
func TestListPreviewsHidesAndRevokesBrowserDebugPorts(t *testing.T) {
	t.Parallel()

	var mu sync.Mutex
	var revoked []string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodGet {
			fmt.Fprint(w, `{"previews":[`+
				`{"id":"pv-browser","port":38635,"url":"https://preview.example/p/browser/","process":"chrome"},`+
				`{"id":"pv-browser2","port":36651,"url":"https://preview.example/p/browser2/","process":"agent-browser-l"},`+
				`{"id":"pv-app","port":4173,"url":"https://preview.example/p/app/","process":"python3"}]}`)
			return
		}
		mu.Lock()
		revoked = append(revoked, r.URL.Path)
		mu.Unlock()
		w.WriteHeader(http.StatusNoContent)
	}))
	t.Cleanup(srv.Close)

	c := NewClient(srv.URL, "key", "")
	got, err := c.ListPreviews(context.Background(), "chat-1")
	require.NoError(t, err)
	require.Len(t, got, 1)
	require.Equal(t, "pv-app", got[0].ID)

	mu.Lock()
	defer mu.Unlock()
	require.ElementsMatch(t, []string{
		"/deca/v1/preview/session/pv-browser",
		"/deca/v1/preview/session/pv-browser2",
	}, revoked)
}
