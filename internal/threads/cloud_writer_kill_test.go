package threads

import (
	"bufio"
	"bytes"
	"context"
	"fmt"
	"os"
	"os/exec"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/charmbracelet/crush/internal/message"
	"github.com/stretchr/testify/require"
)

func getenv(name string) string { return os.Getenv(name) }

const childReadyPrefix = "CLOUD_WRITER_READY"

// TestCloudWriterChildProcess is the child half of the kill test. It does
// nothing unless the parent sets STAR_CW_CHILD=1.
func TestCloudWriterChildProcess(t *testing.T) {
	if os.Getenv("STAR_CW_CHILD") != "1" {
		return
	}
	baseURL := os.Getenv("STAR_CW_URL")
	session := os.Getenv("STAR_CW_SESSION")
	apiKey := os.Getenv("STAR_CW_KEY")
	intervalMs, _ := strconv.Atoi(os.Getenv("STAR_CW_INTERVAL_MS"))
	ttlMs, _ := strconv.Atoi(os.Getenv("STAR_CW_TTL_MS"))
	title := os.Getenv("STAR_CW_TITLE")
	client := NewClient(baseURL, session, apiKey)
	writer := NewCloudWriter(client, "cloud-box", "deca-2.6-mini")
	writer.SetLease(time.Duration(intervalMs)*time.Millisecond, time.Duration(ttlMs)*time.Millisecond)
	ctx := context.Background()

	thread, minted, err := writer.StartTurn(ctx, testProject, title, "")
	if err != nil {
		t.Fatalf("StartTurn: %v", err)
	}
	msg := message.Message{
		ID:        "child-msg-1",
		SessionID: "sess-child",
		Role:      message.User,
		Parts:     []message.ContentPart{message.TextContent{Text: "Start the cloud job"}},
	}
	if err := writer.AppendMessage(ctx, msg); err != nil {
		t.Fatalf("AppendMessage: %v", err)
	}
	helper, err := writer.CreateHelper(ctx, "worker")
	if err != nil {
		t.Fatalf("CreateHelper: %v", err)
	}
	if _, err := writer.UpdateHelper(ctx, helper.ID, RunRunning); err != nil {
		t.Fatalf("UpdateHelper: %v", err)
	}
	if err := writer.Heartbeat(ctx); err != nil {
		t.Fatalf("Heartbeat: %v", err)
	}
	writer.StartHeartbeat(ctx)
	fmt.Printf("%s thread=%s run=%s title=%s\n", childReadyPrefix, thread.ID, minted.Run.ID, title)
	os.Stdout.Sync()
	select {}
}

func startCloudWriterChild(t *testing.T, baseURL, session, apiKey string) (*exec.Cmd, *bufio.Scanner, *bytes.Buffer) {
	t.Helper()
	title := fmt.Sprintf("cloud-thread-%d", time.Now().UnixNano())
	cmd := exec.Command(os.Args[0], "-test.run=^TestCloudWriterChildProcess$", "-test.v")
	env := append(os.Environ(),
		"STAR_CW_CHILD=1",
		"STAR_CW_URL="+baseURL,
		"STAR_CW_SESSION="+session,
		"STAR_CW_KEY="+apiKey,
		"STAR_CW_INTERVAL_MS=100",
		"STAR_CW_TTL_MS=400",
		"STAR_CW_TITLE="+title,
	)
	cmd.Env = env
	stdout, err := cmd.StdoutPipe()
	require.NoError(t, err)
	var stderr bytes.Buffer
	cmd.Stderr = &stderr
	require.NoError(t, cmd.Start())
	t.Cleanup(func() {
		if cmd.Process != nil {
			_ = cmd.Process.Kill()
		}
	})
	return cmd, bufio.NewScanner(stdout), &stderr
}

func readChildReady(t *testing.T, scanner *bufio.Scanner, stderr *bytes.Buffer, cmd *exec.Cmd) string {
	t.Helper()
	lines := make(chan string, 1)
	go func() {
		for scanner.Scan() {
			line := scanner.Text()
			if strings.HasPrefix(line, childReadyPrefix) {
				lines <- line
				return
			}
		}
		lines <- ""
	}()
	select {
	case line := <-lines:
		require.NotEmpty(t, line, "child did not print readiness; stderr: %s", stderr.String())
		return line
	case <-time.After(15 * time.Second):
		_ = cmd.Process.Kill()
		t.Fatalf("child timed out before readiness; stderr: %s", stderr.String())
		return ""
	}
}

func parseChildReady(t *testing.T, line string) (string, string) {
	t.Helper()
	var threadID, runID string
	for _, field := range strings.Fields(line) {
		if value, ok := strings.CutPrefix(field, "thread="); ok {
			threadID = value
		}
		if value, ok := strings.CutPrefix(field, "run="); ok {
			runID = value
		}
	}
	require.NotEmpty(t, threadID, "child readiness had no thread id: %s", line)
	require.NotEmpty(t, runID, "child readiness had no run id: %s", line)
	return threadID, runID
}

func parseChildReadyTitle(line string) string {
	for _, field := range strings.Fields(line) {
		if value, ok := strings.CutPrefix(field, "title="); ok {
			return value
		}
	}
	return os.Getenv("STAR_CW_TITLE")
}
