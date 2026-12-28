package cloud

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"slices"
	"strings"
)

// ThreadEvent is one event in a cloud thread, as GET /deca/v1/threads/{id}
// returns it. The payload of a message event carries the role and parts.
type ThreadEvent struct {
	ID        int             `json:"id"`
	Sequence  int             `json:"sequence"`
	Kind      string          `json:"kind"`
	ThreadID  string          `json:"thread_id"`
	CreatedAt string          `json:"created_at"`
	Payload   json.RawMessage `json:"payload"`
}

// ThreadDetail is a cloud thread with its events. It is the read side of a
// cloud search hit: opening a hit shows this thread read-only.
type ThreadDetail struct {
	Thread struct {
		ID         string `json:"id"`
		Title      string `json:"title"`
		ProjectKey string `json:"project_key"`
		State      string `json:"state"`
		CreatedAt  string `json:"created_at"`
		UpdatedAt  string `json:"updated_at"`
	} `json:"thread"`
	Events []ThreadEvent `json:"events"`
}

// TranscriptLine is one speaker's text in a read-only cloud transcript.
type TranscriptLine struct {
	Role string `json:"role"`
	Text string `json:"text"`
}

// ThreadTranscript is a cloud thread reduced to what a reader needs: its
// title, project, age and the words said in it, in order.
type ThreadTranscript struct {
	ThreadID   string           `json:"thread_id"`
	Title      string           `json:"title"`
	ProjectKey string           `json:"project_key"`
	State      string           `json:"state"`
	CreatedAt  string           `json:"created_at"`
	UpdatedAt  string           `json:"updated_at"`
	Lines      []TranscriptLine `json:"lines"`
}

// GetThread reads one cloud thread with its events. The thread id is the
// thread_id a search hit carries.
func (c *Client) GetThread(ctx context.Context, threadID string) (ThreadDetail, error) {
	threadID = strings.TrimSpace(threadID)
	if threadID == "" {
		return ThreadDetail{}, errors.New("A cloud thread id is required")
	}
	body, status, err := c.doOnce(ctx, http.MethodGet, "/deca/v1/threads/"+url.PathEscape(threadID), nil)
	if err != nil {
		return ThreadDetail{}, err
	}
	switch {
	case status == http.StatusUnauthorized || status == http.StatusForbidden:
		return ThreadDetail{}, errors.New("Opening the cloud thread was refused; sign in again with `star login`")
	case status == http.StatusNotFound:
		return ThreadDetail{}, errors.New("The account API has no such cloud thread (HTTP 404)")
	case status != http.StatusOK:
		return ThreadDetail{}, fmt.Errorf("Cloud thread read failed: HTTP %d: %s", status, truncate(string(body), 200))
	}
	var out ThreadDetail
	if err := json.Unmarshal(body, &out); err != nil {
		return ThreadDetail{}, fmt.Errorf("Failed to decode the cloud thread: %w", err)
	}
	if out.Thread.ID == "" {
		out.Thread.ID = threadID
	}
	return out, nil
}

// Transcript turns the thread's message events into ordered transcript lines.
func (d ThreadDetail) Transcript() ThreadTranscript {
	out := ThreadTranscript{
		ThreadID:   d.Thread.ID,
		Title:      d.Thread.Title,
		ProjectKey: d.Thread.ProjectKey,
		State:      d.Thread.State,
		CreatedAt:  d.Thread.CreatedAt,
		UpdatedAt:  d.Thread.UpdatedAt,
		Lines:      []TranscriptLine{},
	}
	events := slices.Clone(d.Events)
	slices.SortStableFunc(events, func(a, b ThreadEvent) int {
		return a.Sequence - b.Sequence
	})
	for _, event := range events {
		if event.Kind != "" && event.Kind != "message" {
			continue
		}
		var payload struct {
			Role  string `json:"role"`
			Parts []struct {
				Type     string `json:"type"`
				Text     string `json:"text"`
				Thinking string `json:"thinking"`
				Content  string `json:"content"`
				Name     string `json:"name"`
				Input    string `json:"input"`
			} `json:"parts"`
		}
		if err := json.Unmarshal(event.Payload, &payload); err != nil {
			continue
		}
		var pieces []string
		for _, part := range payload.Parts {
			switch part.Type {
			case "text":
				if text := strings.TrimSpace(part.Text); text != "" {
					pieces = append(pieces, text)
				}
			case "reasoning":
				if text := strings.TrimSpace(part.Thinking); text != "" {
					pieces = append(pieces, text)
				}
			case "tool_call":
				call := strings.TrimSpace(strings.TrimSpace(part.Name) + " " + strings.TrimSpace(part.Input))
				if call != "" {
					pieces = append(pieces, call)
				}
			case "tool_result":
				if text := strings.TrimSpace(part.Content); text != "" {
					pieces = append(pieces, text)
				}
			default:
				if text := strings.TrimSpace(part.Text); text != "" {
					pieces = append(pieces, text)
				}
			}
		}
		text := strings.TrimSpace(strings.Join(pieces, "\n"))
		if text == "" {
			continue
		}
		text = NormalizeAgentText(text)
		out.Lines = append(out.Lines, TranscriptLine{
			Role: transcriptRole(payload.Role),
			Text: text,
		})
	}
	return out
}

// transcriptRole names the speaker in plain words for a read-only transcript.
func transcriptRole(role string) string {
	switch strings.ToLower(strings.TrimSpace(role)) {
	case "user":
		return "you"
	case "assistant":
		return "star"
	case "tool":
		return "tool"
	case "":
		return "message"
	}
	return role
}
