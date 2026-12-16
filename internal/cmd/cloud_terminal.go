package cmd

// cloud-terminal opens a terminal on the cloud machine a thread's run
// lives on (GenLabsAI/star#54).
//
// The local side is a bridge, not a shell: the desktop app spawns this
// command in its own pty, and every keystroke travels to a shell running
// on the cloud run. So the prompt, the files and the machine name all
// belong to the cloud, and `uname -n` or `pwd` answer for that machine.

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/signal"
	"path/filepath"
	"strings"

	"github.com/charmbracelet/crush/internal/cloud"
	"github.com/charmbracelet/crush/internal/config"
	"github.com/charmbracelet/x/term"
	"github.com/spf13/cobra"
	xterm "golang.org/x/term"
)

var (
	cloudTerminalSessionFlag string
	cloudTerminalNameFlag    string
)

var cloudTerminalCmd = &cobra.Command{
	Use:   "cloud-terminal",
	Short: "Open a shell on the cloud machine a thread runs on",
	Long: `Open a shell on the cloud machine a thread runs on.

Star Desktop lists this as the "Star cloud machine" terminal. The local
side is a bridge: the shell, its files and its machine name all belong to
the cloud run, so uname -n and pwd answer for the cloud machine, not for
this computer.

It needs a GenLabs sign-in: run star login, or set DECA_API_KEY.`,
	Args: cobra.NoArgs,
	RunE: runCloudTerminal,
}

func init() {
	cloudTerminalCmd.Flags().StringVar(&cloudTerminalSessionFlag, "session", "", "Star chat session id (default: this directory)")
	cloudTerminalCmd.Flags().StringVar(&cloudTerminalNameFlag, "name", "", "Title for the thread the terminal belongs to")
	rootCmd.AddCommand(cloudTerminalCmd)
}

// cloudTerminalEntry is one thread and its run in the local state file, so
// every open and close lands on the same run record instead of creating a
// new one per tab.
type cloudTerminalEntry struct {
	ThreadID string `json:"thread_id"`
	RunID    string `json:"run_id"`
	Title    string `json:"title,omitempty"`
}

func runCloudTerminal(cmd *cobra.Command, _ []string) error {
	ctx, stop := signal.NotifyContext(context.Background(),
		append([]os.Signal{os.Interrupt}, cloudTerminalTerminateSignals()...)...)
	defer stop()

	if os.Getenv("DECA_API_KEY") == "" && cloud.StoredSessionID() == "" {
		return errors.New("Cloud terminal needs a GenLabs sign-in: run `star login`, or set DECA_API_KEY")
	}

	cwd, err := os.Getwd()
	if err != nil {
		return fmt.Errorf("Failed to read the working directory: %w", err)
	}
	key := cloudTerminalSessionFlag
	if key == "" {
		key = cloudTerminalKeyFor(cwd)
	}
	title := cloudTerminalNameFlag
	if title == "" {
		title = "Star Desktop terminal — " + filepath.Base(cwd)
	}

	client := cloud.NewClient(cloud.APIBaseURL(), os.Getenv("DECA_API_KEY"), os.Getenv("DECA_AGENT_WORKER_TOKEN"))

	state := loadCloudTerminals()
	entry := state[key]
	if entry.ThreadID == "" {
		repo := cloud.ResolveRepo(ctx, cwd, "")
		thread, terr := client.CreateThread(ctx, cloud.ProjectKey(repo), title)
		if terr != nil {
			return fmt.Errorf("Cloud terminal could not reach the cloud: %w", terr)
		}
		entry.ThreadID = thread.ID
		entry.Title = title
		state[key] = entry
	}
	if entry.RunID == "" {
		runID, rerr := cloudTerminalNewRun(ctx, client, entry.ThreadID)
		if rerr != nil {
			return rerr
		}
		entry.RunID = runID
		state[key] = entry
		saveCloudTerminals(state)
	}

	cols, rows := cloudTerminalSize()
	session, conn, err := openCloudTerminal(ctx, client, entry.RunID, cols, rows)
	if err != nil && cloudTerminalRunGone(err) {
		// The run a previous tab used has ended: put the new terminal on a
		// fresh run in the same thread, so its open and close stay on the
		// thread's trail.
		runID, rerr := cloudTerminalNewRun(ctx, client, entry.ThreadID)
		if rerr != nil {
			return rerr
		}
		entry.RunID = runID
		state[key] = entry
		saveCloudTerminals(state)
		cols, rows = cloudTerminalSize()
		session, conn, err = openCloudTerminal(ctx, client, runID, cols, rows)
	}
	if err != nil {
		return err
	}
	defer func() {
		_ = client.CloseRunTerminal(context.Background(), session.RunID, session.SessionID)
	}()

	// Name the tab after the machine, so the pane says where it is even
	// before the shell answers.
	fmt.Fprint(os.Stdout, "\x1b]0;Star cloud machine\x07")
	fmt.Fprint(os.Stdout, "\x1b[2mStar cloud machine.\x1b[0m Commands here run on the cloud, not on this computer.\r\nStart-up takes about a minute. Type exit to close.\r\n\r\n")

	restore := func() {}
	if term.IsTerminal(os.Stdin.Fd()) {
		if raw, rerr := xterm.MakeRaw(int(os.Stdin.Fd())); rerr == nil {
			restore = func() { _ = xterm.Restore(int(os.Stdin.Fd()), raw) }
		}
	}
	defer restore()

	winch := make(chan os.Signal, 1)
	if sigs := cloudTerminalResizeSignals(); len(sigs) > 0 {
		signal.Notify(winch, sigs...)
		defer signal.Stop(winch)
	}

	// Cloud output -> this screen. The shell exiting ends the session.
	ended := make(chan struct{})
	go func() {
		defer close(ended)
		for {
			data, rerr := conn.Read()
			if len(data) > 0 {
				if _, werr := os.Stdout.Write(data); werr != nil {
					return
				}
			}
			if rerr != nil {
				return
			}
		}
	}()

	// This keyboard -> the cloud pty.
	go func() {
		buf := make([]byte, 4096)
		for {
			n, rerr := os.Stdin.Read(buf)
			if n > 0 {
				if _, werr := conn.Write(buf[:n]); werr != nil {
					return
				}
			}
			if rerr != nil {
				return
			}
		}
	}()

	for {
		select {
		case <-ended:
			fmt.Fprint(os.Stdout, "\r\n\x1b[2mStar cloud terminal closed.\x1b[0m\r\n")
			return nil
		case <-ctx.Done():
			_ = conn.Close()
			<-ended
			return nil
		case <-winch:
			if c, r, ok := cloudTerminalPaneSize(); ok {
				_ = conn.Resize(c, r)
			}
		}
	}
}

// cloudTerminalNewRun creates a run in the thread and returns its id.
func cloudTerminalNewRun(ctx context.Context, client *cloud.Client, threadID string) (string, error) {
	run, err := client.CreateRun(ctx, threadID, "deca cloud", cloudTerminalModel())
	if err != nil {
		return "", fmt.Errorf("Cloud terminal could not create its run: %w", err)
	}
	return run.ID, nil
}

// openCloudTerminal asks for a terminal on the run and attaches to its
// relay. A failed attach closes the session so no shell is left running
// with nobody watching it.
func openCloudTerminal(ctx context.Context, client *cloud.Client, runID string, cols, rows int) (cloud.RunTerminal, *cloud.TerminalConn, error) {
	session, err := client.OpenRunTerminal(ctx, runID, cols, rows)
	if err != nil {
		return cloud.RunTerminal{}, nil, fmt.Errorf("Cloud terminal could not open: %w", err)
	}
	conn, err := client.DialRunTerminal(ctx, session)
	if err != nil {
		_ = client.CloseRunTerminal(context.Background(), runID, session.SessionID)
		return cloud.RunTerminal{}, nil, fmt.Errorf("Cloud terminal could not attach: %w", err)
	}
	return session, conn, nil
}

// cloudTerminalRunGone reports whether an open failed because the run a
// previous tab used has ended.
func cloudTerminalRunGone(err error) bool {
	if err == nil {
		return false
	}
	msg := err.Error()
	return strings.Contains(msg, "no such run") || strings.Contains(msg, "HTTP 404")
}

// cloudTerminalModel labels the run record. The terminal does not call a
// model, so this only needs to be the model the cloud runs use by default.
func cloudTerminalModel() string {
	if model := strings.TrimSpace(os.Getenv("DECA_MODEL")); model != "" {
		return model
	}
	return "deca-2.5-mini"
}

// cloudTerminalKeyFor is the state key for a workspace with no chat id
// given: one entry per directory, so reopening a terminal from the same
// workspace reuses its thread.
func cloudTerminalKeyFor(dir string) string {
	sum := sha256.Sum256([]byte(dir))
	return "dir-" + hex.EncodeToString(sum[:8])
}

// cloudTerminalSize is the opening PTY size. The first pane resize
// corrects it, so a non-terminal caller gets a sane default.
func cloudTerminalSize() (cols, rows int) {
	if c, r, ok := cloudTerminalPaneSize(); ok {
		return c, r
	}
	return 100, 30
}

func cloudTerminalPaneSize() (cols, rows int, ok bool) {
	c, r, err := term.GetSize(os.Stdout.Fd())
	if err != nil || c <= 0 || r <= 0 {
		return 0, 0, false
	}
	return c, r, true
}

// cloudTerminalStatePath is the state file, beside the signed-in session.
func cloudTerminalStatePath() string {
	cfg := config.GlobalConfig()
	if cfg == "" {
		return ""
	}
	return filepath.Join(filepath.Dir(cfg), "cloud-terminals.json")
}

func loadCloudTerminals() map[string]cloudTerminalEntry {
	out := map[string]cloudTerminalEntry{}
	path := cloudTerminalStatePath()
	if path == "" {
		return out
	}
	data, err := os.ReadFile(path)
	if err != nil {
		return out
	}
	_ = json.Unmarshal(data, &out)
	return out
}

// saveCloudTerminals writes the state atomically and quietly: losing it
// only means the next open makes a new thread.
func saveCloudTerminals(entries map[string]cloudTerminalEntry) {
	path := cloudTerminalStatePath()
	if path == "" {
		return
	}
	data, err := json.MarshalIndent(entries, "", "  ")
	if err != nil {
		return
	}
	data = append(data, '\n')
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		return
	}
	tmp := path + ".tmp"
	if err := os.WriteFile(tmp, data, 0o600); err != nil {
		return
	}
	if err := os.Rename(tmp, path); err != nil {
		_ = os.Remove(tmp)
	}
}
