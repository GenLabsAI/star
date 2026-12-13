// Package fork is the one description of what forking a conversation does,
// and the one implementation behind every way Star lets a user fork: the
// Fork key and menu in the terminal, `star run --fork`, and the Fork action
// in Star Desktop (which reaches it over the ACP `session/fork` call).
//
// A fork:
//
//   - makes a new conversation from an existing one;
//   - gives the new conversation the same history as the original, up to
//     and including one message: the fork point;
//   - lets the new conversation continue on its own;
//   - leaves the original conversation exactly as it was.
//
// A fork with no named point stops at the end of the last turn, which is
// the newest user or assistant message the user can see.
//
// A fork is refused while the conversation is running, while it runs on the
// cloud, when it does not exist, and when it has no message to fork at.
// Every platform refuses with the same sentence, so a rule learned in the
// terminal reads the same in Star Desktop.
package fork

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"strings"

	"github.com/charmbracelet/crush/internal/message"
	"github.com/charmbracelet/crush/internal/session"
)

// Kind names why a fork was refused.
type Kind int

const (
	// Unknown means the conversation to fork does not exist.
	Unknown Kind = iota
	// Running means the conversation still has a turn in flight.
	Running
	// Cloud means the conversation runs on the cloud.
	Cloud
	// NoHistory means the conversation has no message a fork can stop at.
	NoHistory
	// Point means the named message is not a fork point of the conversation.
	Point
)

// Refusal says, in the words every platform uses, why a fork did not
// happen. It implements error so it travels back through the daemon and the
// ACP connection unchanged.
type Refusal struct {
	Kind Kind
	// Detail is the conversation ID for Unknown and the message ID for
	// Point.
	Detail string
}

// The shared refusals. A platform that can see a case the shared fork cannot
// (the terminal alone knows whether a conversation runs on the cloud)
// refuses with the same value, so the sentence stays the same.
var (
	ErrRunning   = Refusal{Kind: Running}
	ErrCloud     = Refusal{Kind: Cloud}
	ErrNoHistory = Refusal{Kind: NoHistory}
	ErrPoint     = Refusal{Kind: Point}
)

// NotFound is the refusal for a conversation that does not exist.
func NotFound(sessionID string) Refusal {
	return Refusal{Kind: Unknown, Detail: sessionID}
}

// Error is the sentence the user reads on every platform.
func (r Refusal) Error() string {
	switch r.Kind {
	case Unknown:
		if r.Detail == "" {
			return "A conversation is needed to fork."
		}
		return fmt.Sprintf("Conversation %q was not found.", r.Detail)
	case Running:
		return "Cannot fork this conversation while it is running. Wait for it to finish, then try again."
	case Cloud:
		return "Cannot fork a conversation that runs on the cloud. Turn cloud mode off, then fork it."
	case NoHistory:
		return "Cannot fork this conversation: it has no messages to fork at yet."
	case Point:
		return "Cannot fork from that message: it is not a message of this conversation."
	default:
		return "Cannot fork this conversation."
	}
}

// HTTPStatus is the status the daemon answers a refusal with.
func (r Refusal) HTTPStatus() int {
	switch r.Kind {
	case Unknown:
		return http.StatusNotFound
	case Running:
		return http.StatusConflict
	default:
		return http.StatusUnprocessableEntity
	}
}

// AsRefusal reports the refusal err carries. A refusal that crossed the
// daemon as text is found by its sentence, so a client repeats it unchanged
// instead of wrapping it in its own words.
func AsRefusal(err error) (Refusal, bool) {
	if err == nil {
		return Refusal{}, false
	}
	var refusal Refusal
	if errors.As(err, &refusal) {
		return refusal, true
	}
	text := err.Error()
	for _, known := range []Refusal{ErrRunning, ErrCloud, ErrNoHistory, ErrPoint} {
		if strings.Contains(text, known.Error()) {
			return known, true
		}
	}
	const prefix = `Conversation "`
	const suffix = `" was not found.`
	if i := strings.Index(text, prefix); i >= 0 {
		rest := text[i+len(prefix):]
		if j := strings.Index(rest, suffix); j >= 0 {
			return NotFound(rest[:j]), true
		}
	}
	return Refusal{}, false
}

// Message renders a fork error for the user. A refusal reads as its own
// sentence; anything else is prefixed, because the platform cannot explain
// it.
func Message(err error) string {
	if err == nil {
		return ""
	}
	if refusal, ok := AsRefusal(err); ok {
		return refusal.Error()
	}
	return "Failed to fork the conversation: " + err.Error()
}

// Sessions is the conversation service a fork reads and writes.
type Sessions interface {
	Get(ctx context.Context, id string) (session.Session, error)
	Fork(ctx context.Context, sourceSessionID, upToMessageID, title string) (session.Session, error)
}

// Messages is the message service a fork reads and settles.
type Messages interface {
	FlushAll(ctx context.Context) error
	List(ctx context.Context, sessionID string) ([]message.Message, error)
}

// Monitor is the running-turn side of a workspace: it settles a turn in
// flight for readers, and says whether a conversation still has one. The
// agent coordinator satisfies it.
type Monitor interface {
	ListSettledMessages(ctx context.Context, sessionID string) ([]message.Message, error)
	IsSessionBusy(sessionID string) bool
}

// Stores is what one fork runs on. Build it with New and WithMonitor.
type Stores struct {
	sessions Sessions
	messages Messages
	monitor  Monitor
}

// New builds the stores a fork runs on.
func New(sessions Sessions, messages Messages) *Stores {
	return &Stores{sessions: sessions, messages: messages}
}

// WithMonitor adds the agent coordinator, so a fork refuses a conversation
// that is running and reads the transcript the user sees. It returns the
// same value for chaining; a Stores is built once per fork. Callers that
// have no coordinator leave it out.
func (s *Stores) WithMonitor(monitor Monitor) *Stores {
	s.monitor = monitor
	return s
}

// Settled writes buffered and in-flight message state, then returns the
// transcript a fork copies.
func (s *Stores) Settled(ctx context.Context, sessionID string) ([]message.Message, error) {
	if s.monitor != nil {
		if _, err := s.monitor.ListSettledMessages(ctx, sessionID); err != nil {
			return nil, err
		}
	}
	if err := s.messages.FlushAll(ctx); err != nil {
		return nil, err
	}
	return s.messages.List(ctx, sessionID)
}

// Fork copies the conversation up to and including upToMessageID.
func (s *Stores) Fork(ctx context.Context, sourceSessionID, upToMessageID string) (session.Session, error) {
	return s.sessions.Fork(ctx, sourceSessionID, upToMessageID, "")
}

// Thread forks sourceSessionID into a new conversation and returns it.
//
// messageID is the fork point, inclusive. An empty messageID means the end
// of the last turn. The copy carries the same history up to that point, has
// its own ID and title, and leaves the source untouched.
func Thread(ctx context.Context, stores *Stores, sourceSessionID, messageID string) (session.Session, error) {
	if stores == nil || stores.sessions == nil || stores.messages == nil {
		return session.Session{}, errors.New("forking needs a conversation and a message store")
	}

	sourceID := strings.TrimSpace(sourceSessionID)
	if sourceID == "" {
		return session.Session{}, Refusal{Kind: Unknown}
	}
	if _, err := stores.sessions.Get(ctx, sourceID); err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return session.Session{}, NotFound(sourceID)
		}
		return session.Session{}, fmt.Errorf("failed to read the conversation: %w", err)
	}

	// A turn in flight is not a fork point: its messages are still being
	// written and the model may still change them.
	if stores.monitor != nil && stores.monitor.IsSessionBusy(sourceID) {
		return session.Session{}, ErrRunning
	}

	msgs, err := stores.Settled(ctx, sourceID)
	if err != nil {
		return session.Session{}, err
	}

	point, err := PointOf(msgs, messageID)
	if err != nil {
		return session.Session{}, err
	}

	forked, err := stores.Fork(ctx, sourceID, point)
	if err != nil {
		return session.Session{}, err
	}
	slog.Info("Conversation forked",
		"source", sourceID, "fork", forked.ID, "point", point)
	return forked, nil
}

// IsPoint reports whether a message can end a fork. Only a user or assistant
// message the user can see is a fork point; tool results and hidden messages
// belong to the turn around them and are copied with it.
func IsPoint(msg message.Message) bool {
	if msg.Role != message.User && msg.Role != message.Assistant {
		return false
	}
	return !msg.Content().Hidden
}

// PointOf returns the ID of the message a fork stops at. An empty wanted
// means the newest fork point; the transcript must hold one.
func PointOf(msgs []message.Message, wanted string) (string, error) {
	if wanted != "" {
		for _, msg := range msgs {
			if msg.ID != wanted {
				continue
			}
			if !IsPoint(msg) {
				return "", ErrPoint
			}
			return msg.ID, nil
		}
		return "", ErrPoint
	}
	for i := len(msgs) - 1; i >= 0; i-- {
		if IsPoint(msgs[i]) {
			return msgs[i].ID, nil
		}
	}
	return "", ErrNoHistory
}
