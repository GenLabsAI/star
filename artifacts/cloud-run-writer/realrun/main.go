// Command realrun drives the star cloud writer against a real GenlabsAPI
// backend. It is proof tooling, not part of the product.
package main

import (
	"context"
	"encoding/json"
	"flag"
	"fmt"
	"os"
	"os/signal"
	"syscall"
	"time"

	"github.com/charmbracelet/crush/internal/message"
	"github.com/charmbracelet/crush/internal/threads"
)

func main() {
	mode := flag.String("mode", "live", "live, hold, sweep, or read")
	project := flag.String("project", "github.com/genlabsai/star", "project key")
	title := flag.String("title", "star cloud run writer proof", "thread title")
	wait := flag.Duration("wait", 32*time.Second, "how long a live run stays active")
	ttl := flag.Duration("ttl", threads.DefaultLeaseTTL, "sweep lease ttl")
	threadFlag := flag.String("thread", "", "thread id for read mode")
	flag.Parse()

	baseURL := os.Getenv("STAR_CLOUD_WRITER_BACKEND_URL")
	session := os.Getenv("STAR_CLOUD_WRITER_SESSION")
	apiKey := os.Getenv("STAR_CLOUD_WRITER_API_KEY")
	if baseURL == "" {
		fmt.Fprintln(os.Stderr, "STAR_CLOUD_WRITER_BACKEND_URL is required")
		os.Exit(2)
	}
	client := threads.NewClient(baseURL, session, apiKey)
	ctx := context.Background()

	switch *mode {
	case "live":
		runLive(ctx, client, *project, *title, *wait)
	case "hold":
		runHold(ctx, client, *project, *title)
	case "sweep":
		runSweep(ctx, client, *project, *ttl)
	case "read":
		runRead(ctx, client, *threadFlag)
	default:
		fmt.Fprintf(os.Stderr, "unknown mode %q\n", *mode)
		os.Exit(2)
	}
}

func runLive(ctx context.Context, client *threads.Client, project, title string, wait time.Duration) {
	writer := threads.NewCloudWriter(client, "cloud-box", "deca-2.6-mini")
	thread, minted, err := writer.StartTurn(ctx, project, title, "")
	must("StartTurn", err)
	fmt.Printf("THREAD_STARTED thread=%s run=%s state=%s token_prefix=%s\n",
		thread.ID, minted.Run.ID, minted.Run.State, minted.RunToken[:min(len(minted.RunToken), 9)])

	prompt := message.Message{
		ID:        "proof-prompt-1",
		SessionID: "proof-session",
		Role:      message.User,
		Parts:     []message.ContentPart{message.TextContent{Text: "Say hello from the cloud run."}},
	}
	must("AppendMessage(user)", writer.AppendMessage(ctx, prompt))

	helper, err := writer.CreateHelper(ctx, "researcher")
	must("CreateHelper", err)
	fmt.Printf("HELPER_CREATED id=%s name=%s state=%s\n", helper.ID, helper.Name, helper.State)
	helper, err = writer.UpdateHelper(ctx, helper.ID, threads.RunRunning)
	must("UpdateHelper(running)", err)
	fmt.Printf("HELPER_UPDATED id=%s state=%s\n", helper.ID, helper.State)
	helpers, err := client.ListHelperRuns(ctx, writer.RunID())
	must("ListHelperRuns", err)
	fmt.Printf("HELPERS_LISTED count=%d first_state=%s\n", len(helpers), helpers[0].State)

	must("Heartbeat", writer.Heartbeat(ctx))
	fmt.Printf("HEARTBEAT_SENT at=%s run=%s\n", time.Now().UTC().Format(time.RFC3339), writer.RunID())

	writer.StartHeartbeat(ctx)
	fmt.Printf("HEARTBEAT_LOOP_STARTED interval=%s ttl=%s\n", threads.DefaultHeartbeatInterval, threads.DefaultLeaseTTL)
	deadline := time.Now().Add(wait)
	nextRead := time.Now().Add(1 * time.Second)
	for time.Now().Before(deadline) {
		time.Sleep(1 * time.Second)
		if time.Now().Before(nextRead) {
			continue
		}
		snapshot, err := client.GetThread(ctx, thread.ID, 0)
		must("GetThread(live)", err)
		live := snapshot.Runs[0]
		fmt.Printf("BACKEND_READ at=%s state=%s last_heartbeat_at=%s lease_expires_at=%s lease_seconds=%d events=%d\n",
			time.Now().UTC().Format(time.RFC3339), live.State, live.LastHeartbeatAt, live.LeaseExpiresAt, live.LeaseSeconds, len(snapshot.Events))
		nextRead = nextRead.Add(threads.DefaultHeartbeatInterval)
	}
	writer.StopHeartbeat()

	reply := message.Message{
		ID:        "proof-reply-1",
		SessionID: "proof-session",
		Role:      message.Assistant,
		Model:     "deca-2.6-mini",
		Provider:  "Deca",
		Parts:     []message.ContentPart{message.TextContent{Text: "Hello from the cloud run."}},
	}
	must("AppendMessage(assistant)", writer.AppendMessage(ctx, reply))
	fmt.Printf("REPLY_WRITTEN message=%s\n", reply.ID)

	helper, err = writer.UpdateHelper(ctx, helper.ID, threads.RunDone)
	must("UpdateHelper(done)", err)
	fmt.Printf("HELPER_DONE id=%s state=%s\n", helper.ID, helper.State)

	settled, err := threads.SweepStaleRuns(ctx, client, project, threads.DefaultLeaseTTL, time.Now())
	must("SweepStaleRuns(live)", err)
	fmt.Printf("LIVE_SWEEP_SETTLED count=%d\n", len(settled))

	must("Settle(done)", writer.Settle(ctx, threads.RunDone))
	snapshot, err := client.GetThread(ctx, thread.ID, 100)
	must("GetThread", err)
	fmt.Printf("RUN_SETTLED thread=%s run=%s state=%s ended_at=%s events=%d last_heartbeat_at=%s lease_expires_at=%s lease_seconds=%d\n",
		thread.ID, snapshot.Runs[0].ID, snapshot.Runs[0].State, snapshot.Runs[0].EndedAt, len(snapshot.Events),
		snapshot.Runs[0].LastHeartbeatAt, snapshot.Runs[0].LeaseExpiresAt, snapshot.Runs[0].LeaseSeconds)
}

func runHold(ctx context.Context, client *threads.Client, project, title string) {
	writer := threads.NewCloudWriter(client, "cloud-box", "deca-2.6-mini")
	thread, minted, err := writer.StartTurn(ctx, project, title, "")
	must("StartTurn", err)
	prompt := message.Message{
		ID:        "killed-prompt-1",
		SessionID: "proof-session-killed",
		Role:      message.User,
		Parts:     []message.ContentPart{message.TextContent{Text: "Keep working until the process is killed."}},
	}
	must("AppendMessage(user)", writer.AppendMessage(ctx, prompt))
	helper, err := writer.CreateHelper(ctx, "worker")
	must("CreateHelper", err)
	_, err = writer.UpdateHelper(ctx, helper.ID, threads.RunRunning)
	must("UpdateHelper(running)", err)
	must("Heartbeat", writer.Heartbeat(ctx))
	writer.StartHeartbeat(ctx)
	fmt.Printf("READY thread=%s run=%s title=%s heartbeat_interval=%s lease_ttl=%s\n",
		thread.ID, minted.Run.ID, title, threads.DefaultHeartbeatInterval, threads.DefaultLeaseTTL)
	os.Stdout.Sync()

	sig := make(chan os.Signal, 1)
	signal.Notify(sig, syscall.SIGINT, syscall.SIGTERM)
	<-sig
}

func runSweep(ctx context.Context, client *threads.Client, project string, ttl time.Duration) {
	settled, err := threads.SweepStaleRuns(ctx, client, project, ttl, time.Now())
	must("SweepStaleRuns", err)
	data, _ := json.MarshalIndent(settled, "", "  ")
	fmt.Printf("SWEPT count=%d at=%s\n%s\n", len(settled), time.Now().UTC().Format(time.RFC3339), data)
}

// runRead does one plain backend read and then reads the run through
// Star's recorder. It never calls SweepStaleRuns, so the state it shows is
// whatever the backend's own read-time sweep returned.
func runRead(ctx context.Context, client *threads.Client, threadID string) {
	if threadID == "" {
		fmt.Fprintln(os.Stderr, "--thread is required for read mode")
		os.Exit(2)
	}
	snapshot, err := client.GetThread(ctx, threadID, 100)
	must("GetThread", err)
	if len(snapshot.Runs) == 0 {
		fmt.Fprintln(os.Stderr, "thread has no runs")
		os.Exit(1)
	}
	run := snapshot.Runs[0]
	heartbeats := 0
	for _, event := range snapshot.Events {
		if event.Kind == threads.EventKindHeartbeat {
			heartbeats++
		}
	}
	fmt.Printf("PLAIN_READ at=%s thread=%s run=%s state=%s ended_at=%s last_heartbeat_at=%s lease_expires_at=%s lease_seconds=%d events=%d run_heartbeat_events=%d\n",
		time.Now().UTC().Format(time.RFC3339), threadID, run.ID, run.State, run.EndedAt, run.LastHeartbeatAt, run.LeaseExpiresAt, run.LeaseSeconds, len(snapshot.Events), heartbeats)

	recorder := threads.NewRecorder("", "", "cloud-box")
	recorder.UseClient(client, "github.com/genlabsai/star")
	work, active, err := recorder.ActiveRun(ctx, threadID)
	must("ActiveRun", err)
	fmt.Printf("STAR_ACTIVE_RUN thread=%s run=%s state=%s active=%t ended_at=%s last_heartbeat_at=%s lease_expires_at=%s lease_seconds=%d\n",
		threadID, work.RunID, work.State, active, work.EndedAt, work.LastHeartbeatAt, work.LeaseExpiresAt, work.LeaseSeconds)
	settled, err := threads.SweepStaleRuns(ctx, client, "github.com/genlabsai/star", threads.DefaultLeaseTTL, time.Now())
	must("SweepStaleRuns(fallback)", err)
	fmt.Printf("STAR_FALLBACK_SWEEP settled=%d\n", len(settled))
}

func must(what string, err error) {
	if err != nil {
		fmt.Fprintf(os.Stderr, "%s failed: %v\n", what, err)
		os.Exit(1)
	}
}

func min(a, b int) int {
	if a < b {
		return a
	}
	return b
}
