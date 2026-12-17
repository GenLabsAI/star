package threads

// MessageService is the message store with the account thread attached.
//
// Every message the user or the agent produces appends to the thread as
// it is created or finished, never at the end of the turn. The transcript
// the account holds is therefore complete even if the app closes in the
// middle of a turn. Signed out, the wrapper does nothing and the local
// store is unchanged.

import (
	"context"
	"encoding/json"
	"sync"

	"github.com/charmbracelet/crush/internal/message"
)

// MessageService wraps a message service so each new or finished message
// lands in the conversation's account thread.
type MessageService struct {
	message.Service
	recorder *Recorder

	mu    sync.Mutex
	seen  map[string]string
	count int
}

// WrapMessages attaches the recorder to a message service. A nil recorder
// returns the service unchanged.
func WrapMessages(service message.Service, recorder *Recorder) message.Service {
	if recorder == nil {
		return service
	}
	return &MessageService{
		Service:  service,
		recorder: recorder,
		seen:     map[string]string{},
	}
}

// Raw returns the store underneath the recorder. A turn restored from the
// account is written here, so reading the record never appends to it.
func Raw(service message.Service) message.Service {
	if wrapped, ok := service.(*MessageService); ok {
		return wrapped.Service
	}
	return service
}

// Create stores the message, then appends it to the thread. The append is
// queued, so a slow account never holds a turn open.
func (m *MessageService) Create(ctx context.Context, sessionID string, params message.CreateMessageParams) (message.Message, error) {
	msg, err := m.Service.Create(ctx, sessionID, params)
	if err != nil {
		return msg, err
	}
	if m.recorder.RecordingSuspended(msg.SessionID) {
		return msg, nil
	}
	// A user prompt starts a turn. Hidden continuations and subagent
	// reports are parts of a turn, not new ones.
	if params.Role == message.User && !msg.HasShellCommand() && len(msg.SubAgentReports()) == 0 {
		m.recorder.TurnStarted(ctx, msg.SessionID, msg.Model)
	}
	if m.hasContent(msg) {
		m.appendMessage(msg)
	}
	return msg, nil
}

// Update stores the message, then appends it again when it reached a
// terminal state. A turn with several steps lands each step as it
// finishes, so nothing waits for the end of the turn.
func (m *MessageService) Update(ctx context.Context, msg message.Message) error {
	if err := m.Service.Update(ctx, msg); err != nil {
		return err
	}
	if !m.isTerminal(msg) {
		return nil
	}
	m.appendMessage(msg)
	return nil
}

func (m *MessageService) appendMessage(msg message.Message) {
	if m.recorder.RecordingSuspended(msg.SessionID) {
		return
	}
	payload := MessagePayload(msg)
	if !m.firstTime(msg.ID, payload) {
		return
	}
	if msg.Role == message.Assistant && m.recorder.RunState(msg.SessionID) == RunWaiting {
		// The agent produced output again, so it is no longer waiting on
		// a person.
		m.recorder.RunRunning(context.Background(), msg.SessionID)
	}
	m.recorder.AppendAsync(msg.SessionID, EventKindMessage, payload)
}

// firstTime reports whether this exact message state was not appended
// already, so a repeated update never duplicates an event.
func (m *MessageService) firstTime(id string, payload map[string]any) bool {
	key := payloadKey(payload)
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.seen == nil {
		m.seen = map[string]string{}
	}
	if m.seen[id] == key {
		return false
	}
	if m.count > 10000 {
		m.seen = map[string]string{}
		m.count = 0
	}
	m.seen[id] = key
	m.count++
	return true
}

func (m *MessageService) isTerminal(msg message.Message) bool {
	for _, part := range msg.Parts {
		if _, ok := part.(message.Finish); ok {
			return true
		}
	}
	return false
}

func (m *MessageService) hasContent(msg message.Message) bool {
	for _, part := range msg.Parts {
		switch p := part.(type) {
		case message.TextContent:
			if p.Text != "" {
				return true
			}
		case message.ReasoningContent:
			if p.Thinking != "" {
				return true
			}
		case message.ToolCall, message.ToolResult, message.ShellCommand, message.SubAgentReport:
			return true
		}
	}
	return false
}

// payloadKey is a cheap identity for a message state: its length plus its
// JSON. Two different states of one message never share it.
func payloadKey(payload map[string]any) string {
	data, err := json.Marshal(payload)
	if err != nil {
		return ""
	}
	return string(data)
}
