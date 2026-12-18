package cmd

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"strings"
	"time"

	"github.com/charmbracelet/crush/internal/cloud"
)

// readCloudThreadTranscript reads one cloud thread read-only, for a session
// that is not in the local database: the cloud hit a search returned.
func readCloudThreadTranscript(ctx context.Context, threadID string) (cloud.ThreadTranscript, error) {
	if !cloud.SearchSignedIn() {
		return cloud.ThreadTranscript{}, fmt.Errorf("this machine is not signed in (run `star login`)")
	}
	client := cloud.NewClient(cloud.APIBaseURL(), os.Getenv("DECA_API_KEY"), "")
	ctx, cancel := context.WithTimeout(ctx, 15*time.Second)
	defer cancel()
	detail, err := client.GetThread(ctx, threadID)
	if err != nil {
		return cloud.ThreadTranscript{}, err
	}
	return detail.Transcript(), nil
}

// outputCloudSessionJSON prints a cloud thread in the same JSON shape
// `star session show --json` uses for a local session, so Star Desktop reads
// both the same way. The messages are read-only text parts.
func outputCloudSessionJSON(w io.Writer, transcript cloud.ThreadTranscript) error {
	created := cloudDisplayTime(transcript.CreatedAt)
	modified := cloudDisplayTime(transcript.UpdatedAt)
	if modified == "" {
		modified = created
	}
	id := transcript.ThreadID
	if len(id) > 7 {
		id = id[:7]
	}
	output := sessionShowOutput{
		Meta: sessionShowMeta{
			ID:       id,
			UUID:     transcript.ThreadID,
			Title:    transcript.Title,
			Created:  created,
			Modified: modified,
		},
		Messages: make([]sessionShowMessage, 0, len(transcript.Lines)),
	}
	for index, line := range transcript.Lines {
		output.Messages = append(output.Messages, sessionShowMessage{
			ID:      fmt.Sprintf("%s-%d", transcript.ThreadID, index),
			Role:    cloudMessageRole(line.Role),
			Created: created,
			Parts: []sessionShowPart{{
				Type: "text",
				Text: line.Text,
			}},
		})
	}
	enc := json.NewEncoder(w)
	enc.SetEscapeHTML(false)
	return enc.Encode(output)
}

// outputCloudSessionHuman prints a cloud thread for a person at a terminal.
func outputCloudSessionHuman(w io.Writer, transcript cloud.ThreadTranscript) error {
	title := transcript.Title
	if title == "" {
		title = "(untitled cloud thread)"
	}
	fmt.Fprintf(w, "Cloud thread %s (read-only)\n", transcript.ThreadID)
	fmt.Fprintf(w, "Title:   %s\n", title)
	if transcript.ProjectKey != "" {
		fmt.Fprintf(w, "Project: %s\n", transcript.ProjectKey)
	}
	if state := strings.TrimSpace(transcript.State); state != "" {
		fmt.Fprintf(w, "State:   %s\n", state)
	}
	if created := cloudDisplayTime(transcript.CreatedAt); created != "" {
		fmt.Fprintf(w, "Date:    %s\n", created)
	}
	fmt.Fprintln(w)
	if len(transcript.Lines) == 0 {
		fmt.Fprintln(w, "This cloud thread has no text to show.")
		return nil
	}
	for _, line := range transcript.Lines {
		fmt.Fprintf(w, "%s:\n%s\n\n", line.Role, line.Text)
	}
	return nil
}

// cloudDisplayTime turns the API's timestamp into RFC 3339 when it parses.
func cloudDisplayTime(value string) string {
	value = strings.TrimSpace(value)
	if value == "" {
		return ""
	}
	if t, err := time.Parse(time.RFC3339Nano, value); err == nil {
		return t.Format(time.RFC3339)
	}
	return value
}

// cloudMessageRole maps the plain transcript role back to the role names a
// local session uses.
func cloudMessageRole(role string) string {
	switch strings.ToLower(strings.TrimSpace(role)) {
	case "you":
		return "user"
	case "star":
		return "assistant"
	case "message":
		return "user"
	}
	return role
}
