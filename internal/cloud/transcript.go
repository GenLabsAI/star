package cloud

// Carrying the conversation up with the thread.
//
// A thread that moves to the cloud must keep its earlier turns: the cloud
// agent has to know what was already asked and answered, not just the new
// message. Star owns the transcript, so it renders the whole thing into a
// seed that travels in the first cloud prompt after the move. Later turns
// need no seed: the runner's own chat state carries the conversation from
// there.
//
// Nothing is trimmed. A thread too large to carry refuses the move instead,
// saying how large it is, so the laptop side stays exactly as it was.

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"github.com/charmbracelet/crush/internal/config"
	"github.com/charmbracelet/crush/internal/message"
)

// TranscriptLimit caps the seed text. A cloud prompt is one websocket
// frame from Star to the runner, and the relay and bridge read at most
// 4 MiB; 1 MiB of conversation leaves room for the brief, the request and
// attachments while still carrying a long thread whole.
const TranscriptLimit = 1 << 20

// ErrTranscriptTooLarge means the conversation cannot travel whole. The
// move refuses rather than dropping turns.
var ErrTranscriptTooLarge = errors.New("the thread is too large to move")

// TranscriptSeed renders every message of a session as a seed for a cloud
// turn, and reports how many user turns it carries. An empty transcript
// yields an empty seed and zero turns.
//
// It returns ErrTranscriptTooLarge when the rendered seed is over
// TranscriptLimit; nothing is dropped silently.
func TranscriptSeed(ctx context.Context, msgs message.Service, sessionID string) (seed string, turns int, err error) {
	if msgs == nil || sessionID == "" {
		return "", 0, nil
	}
	// The message service buffers recent writes; flush them so a seed
	// built just after a turn never misses that turn.
	if err := msgs.FlushAll(ctx); err != nil {
		return "", 0, fmt.Errorf("failed to flush the thread: %w", err)
	}
	list, err := msgs.List(ctx, sessionID)
	if err != nil {
		return "", 0, fmt.Errorf("failed to read the thread: %w", err)
	}
	seed, turns = RenderTranscript(list)
	if len(seed) > TranscriptLimit {
		return "", turns, fmt.Errorf("%w: %d turns of conversation are %s (%d bytes), over the %s (%d bytes) a move can carry, and nothing was moved",
			ErrTranscriptTooLarge, turns, mebibytes(len(seed)), len(seed), mebibytes(TranscriptLimit), TranscriptLimit)
	}
	return seed, turns, nil
}

// RenderTranscript formats messages as the seed a cloud agent reads before
// the user's new request. Every user message, assistant reply, tool call
// and tool result appears in order; binary parts are named, not dropped.
func RenderTranscript(list []message.Message) (string, int) {
	var (
		sb    strings.Builder
		turns int
	)
	for _, msg := range list {
		if msg.Role == message.User {
			turns++
			fmt.Fprintf(&sb, "\n=== Turn %d: user ===\n", turns)
		} else {
			fmt.Fprintf(&sb, "\n=== Turn %d: %s ===\n", max(turns, 1), msg.Role)
		}
		for _, part := range msg.Parts {
			switch p := part.(type) {
			case message.TextContent:
				if p.Hidden {
					continue
				}
				sb.WriteString(p.Text)
				sb.WriteString("\n")
			case message.ToolCall:
				fmt.Fprintf(&sb, "[tool call] %s %s\n", p.Name, p.Input)
			case message.ToolResult:
				status := ""
				if p.IsError {
					status = " (failed)"
				}
				fmt.Fprintf(&sb, "[tool result%s] %s: %s\n", status, p.Name, p.Content)
			case message.BinaryContent:
				fmt.Fprintf(&sb, "[attachment] %s (%s)\n", p.Path, p.MIMEType)
			}
		}
	}
	if turns == 0 && sb.Len() == 0 {
		return "", 0
	}

	header := "This thread started on the user's laptop. It moved here with its working tree, " +
		"and every earlier message is below, oldest first. Treat it as your own history: do not " +
		"repeat it, and do not ask the user to restate anything.\n"
	footer := fmt.Sprintf("\n=== End of earlier conversation: %d user turn(s) ===\n"+
		"The user's next message continues this same thread.\n", turns)
	return header + sb.String() + footer, turns
}

// TranscriptSeeded reports whether this session has already sent its
// transcript to a cloud runner. Once the runner owns the history, later
// turns must not resend it or the cloud agent would read every turn twice.
func TranscriptSeeded(sessionID string) bool {
	if sessionID == "" {
		return false
	}
	_, err := os.Stat(transcriptSeedMarker(sessionID))
	return err == nil
}

// MarkTranscriptSeeded records that the cloud runner now owns this
// session's history. The marker lives beside the Star data files so a
// restart does not resend the whole thread.
func MarkTranscriptSeeded(sessionID string) error {
	if sessionID == "" {
		return nil
	}
	path := transcriptSeedMarker(sessionID)
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		return fmt.Errorf("failed to create the cloud seed directory: %w", err)
	}
	if err := os.WriteFile(path, []byte("seeded\n"), 0o600); err != nil {
		return fmt.Errorf("failed to mark the cloud transcript seeded: %w", err)
	}
	return nil
}

// transcriptSeedMarker names the per-session marker file. The session id
// is sanitized because subagent ids contain characters unsafe in a name.
func transcriptSeedMarker(sessionID string) string {
	dataDir := filepath.Dir(config.GlobalConfigData())
	return filepath.Join(dataDir, "cloud-seeded", sanitizeName(sessionID))
}
