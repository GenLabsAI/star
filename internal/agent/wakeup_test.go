package agent

import (
	"context"
	"sync"
	"testing"
	"time"

	"github.com/charmbracelet/crush/internal/pubsub"
	"github.com/stretchr/testify/require"
)

type mockWakeupPublisher struct {
	events []pubsub.Event[pubsub.WakeupEvent]
	mu     sync.Mutex
}

func (m *mockWakeupPublisher) Publish(eventType pubsub.EventType, payload pubsub.WakeupEvent) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.events = append(m.events, pubsub.Event[pubsub.WakeupEvent]{
		Type:    eventType,
		Payload: payload,
	})
}

func (m *mockWakeupPublisher) PublishMustDeliver(_ context.Context, eventType pubsub.EventType, payload pubsub.WakeupEvent) {
	m.Publish(eventType, payload)
}

// snapshot copies the published events under the lock: timers publish
// from their own goroutines, so tests must not read the slice directly.
func (m *mockWakeupPublisher) snapshot() []pubsub.Event[pubsub.WakeupEvent] {
	m.mu.Lock()
	defer m.mu.Unlock()
	return append([]pubsub.Event[pubsub.WakeupEvent](nil), m.events...)
}

type mockWakeupScheduledPublisher struct {
	events []pubsub.Event[pubsub.WakeupScheduledEvent]
	mu     sync.Mutex
}

func (m *mockWakeupScheduledPublisher) Publish(eventType pubsub.EventType, payload pubsub.WakeupScheduledEvent) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.events = append(m.events, pubsub.Event[pubsub.WakeupScheduledEvent]{
		Type:    eventType,
		Payload: payload,
	})
}

func (m *mockWakeupScheduledPublisher) PublishMustDeliver(_ context.Context, eventType pubsub.EventType, payload pubsub.WakeupScheduledEvent) {
	m.Publish(eventType, payload)
}

// snapshot copies the published events under the lock; see
// mockWakeupPublisher.snapshot.
func (m *mockWakeupScheduledPublisher) snapshot() []pubsub.Event[pubsub.WakeupScheduledEvent] {
	m.mu.Lock()
	defer m.mu.Unlock()
	return append([]pubsub.Event[pubsub.WakeupScheduledEvent](nil), m.events...)
}

type mockWakeupCanceledPublisher struct {
	events []pubsub.Event[pubsub.WakeupCanceledEvent]
	mu     sync.Mutex
}

func (m *mockWakeupCanceledPublisher) Publish(eventType pubsub.EventType, payload pubsub.WakeupCanceledEvent) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.events = append(m.events, pubsub.Event[pubsub.WakeupCanceledEvent]{
		Type:    eventType,
		Payload: payload,
	})
}

func (m *mockWakeupCanceledPublisher) PublishMustDeliver(_ context.Context, eventType pubsub.EventType, payload pubsub.WakeupCanceledEvent) {
	m.Publish(eventType, payload)
}

// snapshot copies the published events under the lock; see
// mockWakeupPublisher.snapshot.
func (m *mockWakeupCanceledPublisher) snapshot() []pubsub.Event[pubsub.WakeupCanceledEvent] {
	m.mu.Lock()
	defer m.mu.Unlock()
	return append([]pubsub.Event[pubsub.WakeupCanceledEvent](nil), m.events...)
}

func TestWakeupScheduler(t *testing.T) {
	t.Parallel()

	pubWakeup := &mockWakeupPublisher{}
	pubWakeupScheduled := &mockWakeupScheduledPublisher{}
	pubWakeupCanceled := &mockWakeupCanceledPublisher{}

	s := NewWakeupScheduler(pubWakeup, pubWakeupScheduled, pubWakeupCanceled)

	// Test Schedule. Generous timings: under parallel load a 50ms
	// timer can fire late and flake the assertions below.
	delay := 200 * time.Millisecond
	s.Schedule("sess1", delay, "reason1", "prompt1")

	// Verify WakeupScheduledEvent was published
	scheduled := pubWakeupScheduled.snapshot()
	require.Len(t, scheduled, 1)
	require.Equal(t, pubsub.CreatedEvent, scheduled[0].Type)
	require.Equal(t, "sess1", scheduled[0].Payload.SessionID)
	require.Equal(t, "reason1", scheduled[0].Payload.Reason)
	require.Equal(t, "prompt1", scheduled[0].Payload.Prompt)

	// Wait for timer to fire
	time.Sleep(delay * 2)

	// Verify WakeupEvent was published
	fired := pubWakeup.snapshot()
	require.Len(t, fired, 1)
	require.Equal(t, pubsub.UpdatedEvent, fired[0].Type)
	require.Equal(t, "sess1", fired[0].Payload.SessionID)
	require.Equal(t, "reason1", fired[0].Payload.Reason)
	require.Equal(t, "prompt1", fired[0].Payload.Prompt)

	// Test Cancel
	s.Schedule("sess2", delay*10, "reason2", "prompt2")
	s.Cancel("sess2")

	// Verify WakeupCanceledEvent was published
	canceled := pubWakeupCanceled.snapshot()
	require.Len(t, canceled, 1)
	require.Equal(t, pubsub.DeletedEvent, canceled[0].Type)
	require.Equal(t, "sess2", canceled[0].Payload.SessionID)

	// Wait to ensure timer doesn't fire
	time.Sleep(delay * 2)
	require.Len(t, pubWakeup.snapshot(), 1) // still just the first one
}
