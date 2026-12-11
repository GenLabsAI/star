// Command cloudproof runs one real cloud turn through the same code path
// the TUI's /cloud mode uses, and prints what the account recorded.
//
// It is a proof driver, not part of Star: the app, the workspace, the
// cloud client and the thread recorder are the real ones, and every call
// goes to api.genlabs.dev. Run it with the repo's credentials in the
// environment:
//
//	go run ./artifacts/account-threads/cloudproof -data /tmp/star-proof/data-cloud -prompt "Reply with CLOUD"
package main

import (
	"context"
	"flag"
	"fmt"
	"os"
	"time"

	"github.com/charmbracelet/crush/internal/app"
	"github.com/charmbracelet/crush/internal/config"
	"github.com/charmbracelet/crush/internal/db"
	"github.com/charmbracelet/crush/internal/skills"
	"github.com/charmbracelet/crush/internal/workspace"
)

func main() {
	dataDir := flag.String("data", "", "data directory for this run")
	prompt := flag.String("prompt", "Reply with the single word CLOUD. Do not use any tools.", "prompt for the cloud turn")
	timeout := flag.Duration("timeout", 15*time.Minute, "how long to wait for the turn")
	flag.Parse()

	ctx, cancel := context.WithTimeout(context.Background(), *timeout)
	defer cancel()

	cwd, err := os.Getwd()
	must(err, "working directory")
	store, err := config.Init(ctx, cwd, *dataDir, false)
	must(err, "config")
	conn, err := db.Connect(ctx, store.Config().Options.DataDirectory)
	must(err, "database")

	instance := app.New(ctx, conn, store, skills.NewManager(nil, nil, nil))
	defer instance.Shutdown()
	must(instance.InitCoderAgentNonInteractive(ctx), "agent")

	sess, err := instance.Sessions.Create(ctx, "cloud proof")
	must(err, "session")
	fmt.Printf("session=%s\n", sess.ID)
	fmt.Printf("thread_signed_in=%v\n", instance.Threads != nil && instance.Threads.SignedIn())

	ws := workspace.NewAppWorkspace(instance, store)
	completions := instance.RunCompletions().Subscribe(ctx)

	start := time.Now()
	must(ws.AgentRunCloud(ctx, sess.ID, *prompt), "start cloud turn")

	for {
		select {
		case <-ctx.Done():
			fmt.Printf("result=timeout\n")
			os.Exit(2)
		case event, ok := <-completions:
			if !ok {
				fmt.Printf("result=closed\n")
				os.Exit(2)
			}
			run := event.Payload
			if run.SessionID != sess.ID {
				continue
			}
			fmt.Printf("result=done\n")
			fmt.Printf("seconds=%.1f\n", time.Since(start).Seconds())
			fmt.Printf("run_error=%q\n", run.Error)
			fmt.Printf("run_cancelled=%v\n", run.Cancelled)
			// The recorder writes the final state on its own goroutine, so
			// the completion can arrive first. Wait for the write before
			// printing or exiting: a run left running is later closed as
			// failed, which is not what happened.
			state := instance.Threads.RunState(sess.ID)
			deadline := time.Now().Add(10 * time.Second)
			for state != "done" && state != "failed" && state != "stopped" && time.Now().Before(deadline) {
				time.Sleep(50 * time.Millisecond)
				state = instance.Threads.RunState(sess.ID)
			}
			_ = instance.Threads.Flush(context.Background(), sess.ID)
			fmt.Printf("thread_id=%s\n", instance.Threads.ThreadID(ctx, sess.ID))
			fmt.Printf("run_id=%s\n", instance.Threads.RunID(sess.ID))
			fmt.Printf("run_state=%s\n", state)
			return
		}
	}
}

func must(err error, what string) {
	if err != nil {
		fmt.Fprintf(os.Stderr, "%s: %v\n", what, err)
		os.Exit(1)
	}
}
