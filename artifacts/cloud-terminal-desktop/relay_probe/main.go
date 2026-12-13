// Probe one cloud run terminal relay: open a session, attach, and print
// every frame with its arrival time. It says whether the cloud shell
// answers at all before the desktop app is put in front of it.
package main

import (
	"context"
	"fmt"
	"os"
	"time"

	"github.com/charmbracelet/crush/internal/cloud"
)

type frame struct {
	data []byte
	err  error
	at   time.Time
}

func main() {
	ctx := context.Background()
	client := cloud.NewClient(cloud.APIBaseURL(), os.Getenv("DECA_API_KEY"), "")

	runID := os.Getenv("RUN_ID")
	if runID == "" {
		thread, err := client.CreateThread(ctx, "local/none/probe-dd", "relay probe")
		if err != nil {
			fmt.Println("thread:", err)
			return
		}
		run, err := client.CreateRun(ctx, thread.ID, "deca cloud", "deca-2.5-mini")
		if err != nil {
			fmt.Println("run:", err)
			return
		}
		runID = run.ID
	}
	fmt.Println("run", runID, time.Now().Format("15:04:05"))

	session, err := client.OpenRunTerminal(ctx, runID, 100, 30)
	if err != nil {
		fmt.Println("open:", err)
		return
	}
	fmt.Println("session", session.SessionID, "workdir", session.Workdir, "expires", session.ExpiresAt.Format("15:04:05"))
	defer client.CloseRunTerminal(context.Background(), runID, session.SessionID)

	conn, err := client.DialRunTerminal(ctx, session)
	if err != nil {
		fmt.Println("dial:", err)
		return
	}
	defer conn.Close()

	// One reader only: the websocket allows a single reader, and a second
	// one corrupts the frame stream.
	frames := make(chan frame, 16)
	go func() {
		for {
			data, rerr := conn.Read()
			frames <- frame{data: data, err: rerr, at: time.Now()}
			if rerr != nil {
				return
			}
		}
	}()

	typed := false
	deadline := time.After(200 * time.Second)
	for {
		select {
		case f := <-frames:
			if len(f.data) > 0 {
				fmt.Printf("%s got %d bytes: %q\n", f.at.Format("15:04:05"), len(f.data), truncate(string(f.data), 400))
			}
			if f.err != nil {
				fmt.Println("read ended:", f.err, f.at.Format("15:04:05"))
				return
			}
			if !typed {
				typed = true
				time.Sleep(500 * time.Millisecond)
				_, _ = conn.Write([]byte("hostname; pwd; uname -sr; echo PROBE-DONE\n"))
			}
		case <-time.After(15 * time.Second):
			fmt.Println(time.Now().Format("15:04:05"), "15s with no frame")
		case <-deadline:
			return
		}
	}
}

func truncate(s string, n int) string {
	if len(s) <= n {
		return s
	}
	return s[:n] + "…"
}
