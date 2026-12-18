// Command previewedge runs the reference preview edge plus the
// environment-side publisher. It exists so the preview loop can be run
// and recorded without a cloud machine; production runs the same edge
// inside the GenLabs API and the same publisher in the harness.
package main

import (
	"context"
	"flag"
	"fmt"
	"log/slog"
	"net"
	"net/http"
	"os"
	"os/signal"
	"syscall"
	"time"

	"github.com/charmbracelet/crush/internal/preview"
	"github.com/charmbracelet/crush/internal/preview/edge"
	"github.com/charmbracelet/crush/internal/preview/publisher"
)

func main() {
	listen := flag.String("listen", "127.0.0.1:8099", "address for the edge")
	public := flag.String("public", "", "public base URL (default http://<listen>)")
	token := flag.String("token", "dev-preview-token", "admin token for the control routes")
	root := flag.String("root", ".", "workspace to watch")
	session := flag.String("session", "demo", "chat session id the previews belong to")
	interval := flag.Duration("interval", 300*time.Millisecond, "socket poll interval")
	flag.Parse()

	slog.SetDefault(slog.New(slog.NewTextHandler(os.Stdout, &slog.HandlerOptions{Level: slog.LevelInfo})))

	if *public == "" {
		*public = "http://" + *listen
	}
	e := edge.New(edge.Config{
		PublicBase: *public,
		AdminToken: *token,
		TTL:        12 * time.Hour,
	})

	ln, err := net.Listen("tcp", *listen)
	if err != nil {
		fmt.Fprintf(os.Stderr, "previewedge: %v\n", err)
		os.Exit(1)
	}
	srv := &http.Server{Handler: e.Handler(), ReadHeaderTimeout: 10 * time.Second}
	go func() {
		if err := srv.Serve(ln); err != nil && err != http.ErrServerClosed {
			fmt.Fprintf(os.Stderr, "previewedge: %v\n", err)
			os.Exit(1)
		}
	}()

	fmt.Printf("preview edge on %s, publishing from %s\n", *public, *root)

	port := ln.Addr().(*net.TCPAddr).Port
	pub := publisher.New(publisher.Config{
		Root:          *root,
		ChatSessionID: *session,
		Interval:      *interval,
		Ignore:        []int{port},
		Exposer: &publisher.HTTPExposer{
			BaseURL: "http://" + ln.Addr().String() + "/v1",
			Token:   *token,
		},
		OnChange: func(list []preview.Preview) {
			for _, p := range list {
				fmt.Printf("PREVIEW port=%d url=%s\n", p.Port, p.URL)
			}
		},
	})

	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	if err := pub.Run(ctx); err != nil {
		fmt.Fprintf(os.Stderr, "previewedge: %v\n", err)
	}

	shutdown, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	_ = srv.Shutdown(shutdown)
}
