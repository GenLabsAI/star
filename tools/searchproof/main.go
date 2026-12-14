// Command searchproof seeds a database with the sessions the search proof
// records. It writes only sessions, messages and the search index, through the
// real message and search services, so what is recorded is the real product
// reading a real index.
//
// It is a proof tool, not part of Star: nothing in the app calls it.
//
// Usage:
//
//	go run ./tools/searchproof -data <dir> -project <name>
package main

import (
	"context"
	"database/sql"
	"encoding/json"
	"flag"
	"fmt"
	"os"
	"strings"
	"time"

	"github.com/charmbracelet/crush/internal/db"
	"github.com/charmbracelet/crush/internal/message"
	"github.com/charmbracelet/crush/internal/search"
)

// seedMessage is one message in the archive, with how long ago it was said.
type seedMessage struct {
	age   time.Duration
	role  message.MessageRole
	parts []message.ContentPart
}

// seedSession is one conversation in the archive.
type seedSession struct {
	id       string
	title    string
	age      time.Duration
	messages []seedMessage
}

func text(s string) message.TextContent { return message.TextContent{Text: s} }

func answer(age time.Duration, s string) seedMessage {
	return seedMessage{age: age, role: message.Assistant, parts: []message.ContentPart{text(s)}}
}

func said(age time.Duration, s string) seedMessage {
	return seedMessage{age: age, role: message.User, parts: []message.ContentPart{text(s)}}
}

func shell(age time.Duration, command, output string) seedMessage {
	return seedMessage{age: age, role: message.User, parts: []message.ContentPart{
		message.ShellCommand{Command: command, Output: output},
	}}
}

func tool(age time.Duration, name, content string) seedMessage {
	return seedMessage{age: age, role: message.Tool, parts: []message.ContentPart{
		message.ToolResult{ToolCallID: "call-" + name, Name: name, Content: content},
	}}
}

// logNoise is what a long tool output looks like: hundreds of lines that
// mention the same words. It is here to prove that a match deep inside it does
// not outrank a sentence the user typed.
func logNoise(word string) string {
	var b strings.Builder
	for i := 0; i < 400; i++ {
		fmt.Fprintf(&b, "2026-12-12T09:%02d:%02dZ DEBUG %s worker=%d state=idle\n", i%60, (i*7)%60, word, i)
	}
	return b.String()
}

// since is how long ago something in a session happened: the session's own
// age, minus how long after the session started it happened.
func since(sessionAge, after time.Duration) time.Duration {
	return sessionAge - after
}

// archive is the demo history: the kind of work a Star user accumulates, with
// several sessions that only share common words.
func archive(now time.Time) []seedSession {
	hour := time.Hour
	day := 24 * hour
	return []seedSession{
		{
			id: "s-migration", title: "Migrating the billing schema", age: 2 * hour,
			messages: []seedMessage{
				said(since(2*hour, 20*time.Minute), "The migration happy path still fails on the retry step. Can you look at it?"),
				tool(since(2*hour, 18*time.Minute), "view", "scripts/migrate.sh:\n 1  #!/bin/sh\n 2  psql -f up.sql\n 3  psql -f backfill.sql"),
				answer(since(2*hour, 16*time.Minute), "Found it: the retry step re-inserts the invoice row before the migration clears the old one, so the second pass hits a duplicate key."),
				shell(since(2*hour, 15*time.Minute), "./scripts/migrate.sh --dry-run",
					"planning 3 steps\nstep 1 create invoices_v2\nstep 2 backfill 120000 rows\nstep 3 swap tables\nretry step would run twice"),
			},
		},
		{
			id: "s-deploy", title: "Deploy checklist for Friday", age: day,
			messages: []seedMessage{
				said(since(day, 30*time.Minute), "Run the deploy checklist and tell me what is still missing."),
				shell(since(day, 28*time.Minute), "./scripts/deploy.sh staging",
					"building image\nuploading 12 files\nmigrations applied\nhealth check ok"),
				answer(since(day, 26*time.Minute), "The staging deploy is green. The production deploy still needs the DNS change and the on-call sign-off."),
			},
		},
		{
			id: "s-websocket", title: "Websocket timeout in the chat stream", age: 5 * hour,
			messages: []seedMessage{
				said(since(5*hour, 40*time.Minute), "The websocket reconnects every few seconds and then times out."),
				tool(since(5*hour, 35*time.Minute), "bash", logNoise("websocket")),
				answer(since(5*hour, 30*time.Minute), "The reconnect backoff is a flat 100ms and never grows. Make it exponential, capped at 10s, and only reset it after a frame arrives."),
			},
		},
		{
			id: "s-search", title: "Search across sessions", age: 3 * day,
			messages: []seedMessage{
				said(since(3*day, 30*time.Minute), "Search should find the words of every session, not just the titles."),
				answer(since(3*day, 20*time.Minute), "The index stores each part of a message: your words, my answers, the commands and their output."),
			},
		},
		{
			id: "s-invoice", title: "Billing invoice rounding", age: 9 * day,
			messages: []seedMessage{
				said(since(9*day, 10*time.Minute), "The invoice total is off by one cent after the currency change."),
				answer(since(9*day, 8*time.Minute), "Round once, at the end, and store the result in cents."),
			},
		},
		{
			id: "s-nightly", title: "Nightly build is red", age: 12 * day,
			messages: []seedMessage{
				said(since(12*day, 20*time.Minute), "The nightly build fails on linux arm64."),
				shell(since(12*day, 19*time.Minute), "make nightly", "go: toolchain not found\nexit status 1"),
				answer(since(12*day, 18*time.Minute), "The cached toolchain is stale on that runner. Clear the cache and pin the Go version."),
			},
		},
		{
			id: "s-config", title: "Config reload crashes the TUI", age: 20 * day,
			messages: []seedMessage{
				said(since(20*day, 15*time.Minute), "Saving the config crashes the TUI when a provider has no models."),
				answer(since(20*day, 12*time.Minute), "The model list is read before it is validated. Guard the empty case."),
			},
		},
		{
			id: "s-onboarding", title: "Onboarding copy review", age: 25 * day,
			messages: []seedMessage{
				said(since(25*day, 10*time.Minute), "The onboarding screen should say what the app does in the first line, and it should say it in the words a person uses."),
				answer(since(25*day, 8*time.Minute), "Agreed. The first line is the one that stays with them, so it should be the plain one."),
			},
		},
		{
			id: "s-rename", title: "Rename the project to Star", age: 45 * day,
			messages: []seedMessage{
				said(since(45*day, 5*time.Minute), "Rename the binary and the splash to Star, and keep the old config path working."),
				answer(since(45*day, 3*time.Minute), "The splash now draws the wordmark, and the old config path is read when the new one is missing."),
			},
		},
		{
			id: "s-splash", title: "Add a splash banner", age: 60 * day,
			messages: []seedMessage{
				said(since(60*day, 5*time.Minute), "The app should feel instant, so draw a splash before the core starts."),
				answer(since(60*day, 3*time.Minute), "A small Rust launcher paints the banner, then hands the terminal to the core."),
			},
		},
	}
}

// acmeArchive is a second project, so a search can prove that --all finds work
// outside the current project.
func acmeArchive(now time.Time) []seedSession {
	hour := time.Hour
	day := 24 * hour
	return []seedSession{
		{
			id: "a-checkout", title: "Checkout button is dead", age: 6 * hour,
			messages: []seedMessage{
				said(since(6*hour, 25*time.Minute), "The checkout button does nothing on Safari, but it works in Firefox."),
				tool(since(6*hour, 22*time.Minute), "grep", "src/checkout/button.tsx:41: onClick={handleCheckout}\nsrc/checkout/button.tsx:88: disabled={isSafari}"),
				answer(since(6*hour, 20*time.Minute), "The button is disabled by a Safari check that was meant for the old payment widget. Remove it."),
			},
		},
		{
			id: "a-ratelimit", title: "Rate limit the public API", age: 4 * day,
			messages: []seedMessage{
				said(since(4*day, 40*time.Minute), "Add a rate limit of 60 requests a minute per key, and return 429 with a retry-after header."),
				answer(since(4*day, 38*time.Minute), "The limiter is a sliding window in Redis; the header carries the seconds until the next slot."),
			},
		},
	}
}

func main() {
	dataDir := flag.String("data", "", "data directory to seed")
	project := flag.String("project", "star", "which demo project to write: star or acme")
	flag.Parse()
	if *dataDir == "" {
		fmt.Fprintln(os.Stderr, "usage: searchproof -data <dir> [-project star|acme]")
		os.Exit(2)
	}

	ctx := context.Background()
	if err := os.MkdirAll(*dataDir, 0o755); err != nil {
		failf("create data directory: %v", err)
	}
	conn, err := db.Connect(ctx, *dataDir)
	if err != nil {
		failf("connect: %v", err)
	}
	defer conn.Close()

	now := time.Now()
	sessions := archive(now)
	if *project == "acme" {
		sessions = acmeArchive(now)
	}

	svc := search.NewService(conn, message.NewService(db.New(conn)))
	if _, err := conn.ExecContext(ctx, "DELETE FROM messages_fts"); err != nil {
		failf("clear index: %v", err)
	}

	messages := 0
	for _, session := range sessions {
		// A session was last touched when its newest message was said.
		updated := now.Add(-session.age)
		for _, msg := range session.messages {
			if msg.age < session.age {
				updated = now.Add(-msg.age)
			}
		}
		if err := insertSession(ctx, conn, session.id, session.title, updated); err != nil {
			failf("insert session %s: %v", session.id, err)
		}
		for i, msg := range session.messages {
			at := now.Add(-msg.age)
			id := fmt.Sprintf("%s-m%d", session.id, i)
			if err := insertMessage(ctx, conn, id, session.id, msg.role, msg.parts, at); err != nil {
				failf("insert message %s: %v", id, err)
			}
			if err := svc.Index(ctx, message.Message{
				ID:        id,
				SessionID: session.id,
				Role:      msg.role,
				Parts:     msg.parts,
			}); err != nil {
				failf("index message %s: %v", id, err)
			}
			messages++
		}
	}

	fmt.Printf("seeded %d sessions, %d messages into %s\n", len(sessions), messages, *dataDir)
}

func insertSession(ctx context.Context, conn *sql.DB, id, title string, updated time.Time) error {
	_, err := conn.ExecContext(ctx, `
		INSERT OR REPLACE INTO sessions (
			id, title, message_count, prompt_tokens, completion_tokens,
			cost, updated_at, created_at
		) VALUES (?, ?, 0, 0, 0, 0, ?, ?)
	`, id, title, updated.Unix(), updated.Add(-time.Hour).Unix())
	return err
}

func insertMessage(ctx context.Context, conn *sql.DB, id, sessionID string, role message.MessageRole, parts []message.ContentPart, at time.Time) error {
	encoded, err := json.Marshal(parts)
	if err != nil {
		return err
	}
	_, err = conn.ExecContext(ctx, `
		INSERT OR REPLACE INTO messages (id, session_id, role, parts, created_at, updated_at)
		VALUES (?, ?, ?, ?, ?, ?)
	`, id, sessionID, string(role), string(encoded), at.Unix(), at.Unix())
	return err
}

func failf(format string, args ...any) {
	fmt.Fprintf(os.Stderr, format+"\n", args...)
	os.Exit(1)
}
