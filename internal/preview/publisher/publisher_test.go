package publisher

import (
	"context"
	"fmt"
	"sync"
	"testing"
	"time"

	"github.com/charmbracelet/crush/internal/ports"
	"github.com/charmbracelet/crush/internal/preview"
	"github.com/stretchr/testify/require"
)

type fakeExposer struct {
	mu      sync.Mutex
	next    int
	exposed map[int]preview.Preview
	revoked []string
}

func newFakeExposer() *fakeExposer {
	return &fakeExposer{exposed: map[int]preview.Preview{}}
}

func (f *fakeExposer) Expose(_ context.Context, chatSessionID string, port int, process string) (preview.Preview, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.next++
	p := preview.Preview{
		ID:      fmt.Sprintf("p%d", f.next),
		Port:    port,
		URL:     fmt.Sprintf("https://preview.example/p/%s/", chatSessionID),
		Process: process,
	}
	f.exposed[port] = p
	return p, nil
}

func (f *fakeExposer) Revoke(_ context.Context, id string) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.revoked = append(f.revoked, id)
	for port, p := range f.exposed {
		if p.ID == id {
			delete(f.exposed, port)
		}
	}
	return nil
}

func (f *fakeExposer) counts() (int, int) {
	f.mu.Lock()
	defer f.mu.Unlock()
	return len(f.exposed), len(f.revoked)
}

func listener(port int, root string) ports.Listener {
	return ports.Listener{Port: port, Address: "127.0.0.1", PID: 42, Process: "node", CWD: root}
}

func TestStepPublishesNewListenersAndRevokesClosedOnes(t *testing.T) {
	t.Parallel()
	root := t.TempDir()
	exposer := newFakeExposer()
	var live []ports.Listener
	p := New(Config{
		Root:          root,
		ChatSessionID: "session-1",
		Exposer:       exposer,
		ListListeners: func(context.Context) ([]ports.Listener, error) { return live, nil },
	})

	live = []ports.Listener{listener(3000, root)}
	require.NoError(t, p.step(context.Background()))
	require.Len(t, p.List(), 1)
	require.Equal(t, 3000, p.List()[0].Port)

	// The same listener on the next tick must not be published twice.
	require.NoError(t, p.step(context.Background()))
	exposed, revoked := exposer.counts()
	require.Equal(t, 1, exposed)
	require.Equal(t, 0, revoked)

	// A second server joins.
	live = append(live, listener(5173, root))
	require.NoError(t, p.step(context.Background()))
	require.Len(t, p.List(), 2)
	require.Equal(t, 5173, p.List()[1].Port)

	// The first server exits: its URL is revoked at once.
	live = live[1:]
	require.NoError(t, p.step(context.Background()))
	require.Len(t, p.List(), 1)
	exposed, revoked = exposer.counts()
	require.Equal(t, 1, exposed)
	require.Equal(t, 1, revoked)
}

func TestStepIgnoresConfiguredPortsAndOtherWorkspaces(t *testing.T) {
	t.Parallel()
	root := t.TempDir()
	exposer := newFakeExposer()
	live := []ports.Listener{
		listener(8099, root),        // the preview edge itself
		listener(3000, t.TempDir()), // someone else's server
	}
	p := New(Config{
		Root:          root,
		ChatSessionID: "s",
		Exposer:       exposer,
		Ignore:        []int{8099},
		ListListeners: func(context.Context) ([]ports.Listener, error) { return live, nil },
	})
	require.NoError(t, p.step(context.Background()))
	require.Empty(t, p.List())

	live = append(live, listener(3001, root))
	require.NoError(t, p.step(context.Background()))
	require.Len(t, p.List(), 1)
	require.Equal(t, 3001, p.List()[0].Port)
}

func TestRunRevokesEverythingWhenTheEnvironmentStops(t *testing.T) {
	t.Parallel()
	root := t.TempDir()
	exposer := newFakeExposer()
	live := []ports.Listener{listener(3000, root)}
	p := New(Config{
		Root:          root,
		ChatSessionID: "s",
		Exposer:       exposer,
		Interval:      10 * time.Millisecond,
		ListListeners: func(context.Context) ([]ports.Listener, error) { return live, nil },
	})

	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	go func() {
		defer close(done)
		require.NoError(t, p.Run(ctx))
	}()

	require.Eventually(t, func() bool {
		exposed, _ := exposer.counts()
		return exposed == 1
	}, time.Second, 10*time.Millisecond)

	cancel()
	select {
	case <-done:
	case <-time.After(time.Second):
		t.Fatal("publisher did not stop")
	}
	exposed, revoked := exposer.counts()
	require.Equal(t, 0, exposed)
	require.Equal(t, 1, revoked)
}
