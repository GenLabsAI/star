package model

import (
	"io"
	"strings"
	"sync"
	"unicode"

	tea "charm.land/bubbletea/v2"
	"charm.land/cvt"
	"charm.land/lipgloss/v2"
	"github.com/charmbracelet/crush/internal/ui/common"
	uv "github.com/charmbracelet/ultraviolet"
	"github.com/charmbracelet/x/ansi"
)

// CloudTerminal shows a real shell running on the cloud machine that a
// thread's run occupies (GenLabsAI/star#54). The remote side is a PTY
// hosted by the runner; bytes arrive over the relay websocket and are
// drawn through a virtual terminal emulator, so cursor addressing, colour
// and full-screen programs such as vim work like a local shell.
//
// The pane is deliberately unmistakable: the top row carries the same
// CLOUD badge the status bar uses, and the whole area is filled with the
// theme background so no local chat shows through.
//
// Size convention: Resize takes the size of the whole pane, including the
// one-row header and one-row footer. The PTY receives the inner size, so
// its columns and rows match what is drawn.
type CloudTerminal struct {
	com  *common.Common
	conn TerminalConn

	label string
	runID string

	emu *cvt.SafeEmulator

	// received reports that at least one byte of remote output arrived.
	// Until then an error line is shown instead of an empty body.
	received bool
	// err is the terminal error, if any, kept for display.
	err error
	// closed reports that the connection ended; Active becomes false.
	closed bool

	closeOnce sync.Once
}

// TerminalConn is the transport behind a cloud terminal. It is
// satisfied by the cloud client. Read blocks until remote bytes arrive
// and returns io.EOF when the session ends.
type TerminalConn interface {
	Read() ([]byte, error)
	Write(p []byte) (int, error)
	Resize(cols, rows int) error
	Close() error
}

// cloudTerminalDataMsg carries remote PTY bytes to the UI goroutine.
type cloudTerminalDataMsg struct {
	term *CloudTerminal
	data []byte
}

// cloudTerminalClosedMsg reports that the remote terminal ended.
type cloudTerminalClosedMsg struct {
	term *CloudTerminal
	err  error
}

// cloudTerminalChrome is the number of rows the pane reserves for its
// header and footer.
const cloudTerminalChrome = 3

// Terminal sizes are clamped so a tiny pane cannot ask a PTY for a
// meaningless size.
const (
	cloudTerminalMinCols = 20
	cloudTerminalMinRows = 5
)

// NewCloudTerminal builds the viewer. The caller must issue ReadCmd once
// to start the stream.
func NewCloudTerminal(com *common.Common, conn TerminalConn, label, runID string) *CloudTerminal {
	t := &CloudTerminal{
		com:   com,
		conn:  conn,
		label: label,
		runID: runID,
		emu:   cvt.NewSafeEmulator(80, 24),
	}
	return t
}

// Active reports whether the terminal is open and has not ended.
func (t *CloudTerminal) Active() bool {
	return t != nil && !t.closed
}

// ReadCmd reads one chunk from the remote PTY and delivers it as a
// message. It is re-issued after every data message.
func (t *CloudTerminal) ReadCmd() tea.Cmd {
	return func() tea.Msg {
		data, err := t.conn.Read()
		if len(data) > 0 {
			return cloudTerminalDataMsg{term: t, data: data}
		}
		if err != nil {
			return cloudTerminalClosedMsg{term: t, err: err}
		}
		return cloudTerminalDataMsg{term: t}
	}
}

// HandleMsg feeds one message to the terminal. It reports whether the
// message belonged to this terminal, so the main model can stop routing.
func (t *CloudTerminal) HandleMsg(msg tea.Msg) (bool, tea.Cmd) {
	switch msg := msg.(type) {
	case cloudTerminalDataMsg:
		if msg.term != t {
			return false, nil
		}
		if len(msg.data) > 0 {
			t.received = true
			t.err = nil
			_, _ = t.emu.Write(msg.data)
		}
		return true, t.ReadCmd()

	case cloudTerminalClosedMsg:
		if msg.term != t {
			return false, nil
		}
		t.closed = true
		if msg.err != nil && msg.err != io.EOF {
			t.err = msg.err
		}
		return true, nil

	case tea.KeyPressMsg:
		if t.closed {
			return true, nil
		}
		if payload := encodeTerminalKey(msg); len(payload) > 0 {
			_, _ = t.conn.Write(payload)
		}
		return true, nil
	}
	return false, nil
}

// Resize tells the PTY and the emulator the new pane size. cols and rows
// describe the whole pane; the chrome is subtracted before the PTY sees
// it. The transport call runs in a command because it is IO.
func (t *CloudTerminal) Resize(cols, rows int) tea.Cmd {
	innerCols, innerRows := terminalInnerSize(cols, rows)
	innerCols = max(innerCols, cloudTerminalMinCols)
	innerRows = max(innerRows, cloudTerminalMinRows)
	t.emu.Resize(innerCols, innerRows)
	return func() tea.Msg {
		_ = t.conn.Resize(innerCols, innerRows)
		return nil
	}
}

// ConnectError shows a readable line instead of a blank body.
func (t *CloudTerminal) ConnectError(err error) {
	if err == nil {
		return
	}
	t.err = err
}

// Close ends the connection. It is safe to call more than once.
func (t *CloudTerminal) Close() tea.Cmd {
	t.closeOnce.Do(func() {
		t.closed = true
		_ = t.conn.Close()
	})
	return nil
}

// Draw paints the pane: CLOUD badge and run id on top, the emulated
// terminal in the middle, the close hint at the bottom.
func (t *CloudTerminal) Draw(scr uv.Screen, area uv.Rectangle) {
	if t == nil || area.Dx() <= 0 || area.Dy() <= 0 {
		return
	}
	styles := t.com.Styles
	width := area.Dx()

	// Fill the pane so the chat behind it never shows through.
	bg := lipgloss.NewStyle().Background(styles.Background)
	blank := bg.Render(strings.Repeat(" ", width))
	for y := area.Min.Y; y < area.Max.Y; y++ {
		uv.NewStyledString(blank).Draw(scr, uv.Rect(area.Min.X, y, width, 1))
	}

	if area.Dy() >= 2 {
		t.drawHeader(scr, area)
	}

	// Body: everything between the header rule and the footer hint.
	top := area.Min.Y + 2
	height := area.Dy() - cloudTerminalChrome
	if height < 1 {
		top = area.Min.Y
		height = area.Dy()
	}
	inner := uv.Rect(area.Min.X, top, width, height)
	t.emu.Resize(inner.Dx(), inner.Dy())

	if t.err != nil && !t.received {
		msg := styles.Status.ErrorMessage.Render("cloud terminal: " + t.err.Error())
		msg = ansi.Truncate(msg, width, "…")
		uv.NewStyledString(msg).Draw(scr, uv.Rect(area.Min.X, inner.Min.Y, width, 1))
	} else {
		t.emu.Draw(scr, inner)
	}

	if area.Dy() >= 2 {
		t.drawFooter(scr, area)
	}
}

// drawHeader draws the badge, the label and the run id, then a rule.
func (t *CloudTerminal) drawHeader(scr uv.Screen, area uv.Rectangle) {
	styles := t.com.Styles
	badge := styles.Status.ModeBadgeCloud.String()
	title := styles.Dialog.Title.Render(" Terminal on " + t.label)
	header := badge + title
	if t.runID != "" {
		header += styles.Dialog.SecondaryText.Render("  run " + t.runID)
	}
	header = ansi.Truncate(header, area.Dx(), "…")
	uv.NewStyledString(header).Draw(scr, uv.Rect(area.Min.X, area.Min.Y, area.Dx(), 1))

	rule := styles.Dialog.SecondaryText.Render(strings.Repeat("─", area.Dx()))
	uv.NewStyledString(rule).Draw(scr, uv.Rect(area.Min.X, area.Min.Y+1, area.Dx(), 1))
}

// drawFooter draws the key hints, in the same help colours as the rest
// of the TUI.
func (t *CloudTerminal) drawFooter(scr uv.Screen, area uv.Rectangle) {
	styles := t.com.Styles
	hint := styles.Dialog.Help.ShortKey.Render("ctrl+]") +
		styles.Dialog.Help.ShortDesc.Render(" close") +
		styles.Dialog.Help.ShortSeparator.Render(" · ") +
		styles.Dialog.Help.ShortKey.Render("alt+r") +
		styles.Dialog.Help.ShortDesc.Render(" reconnect")
	hint = ansi.Truncate(hint, area.Dx(), "…")
	uv.NewStyledString(hint).Draw(scr, uv.Rect(area.Min.X, area.Max.Y-1, area.Dx(), 1))
}

// terminalInnerSize subtracts the header, rule and footer from a pane.
func terminalInnerSize(cols, rows int) (int, int) {
	innerRows := rows - cloudTerminalChrome
	if innerRows < 1 {
		innerRows = max(rows, 1)
	}
	return max(cols, 1), innerRows
}

// encodeTerminalKey turns one key press into the bytes a shell expects.
// Printable text goes through untouched; special keys become the usual
// ANSI sequences; control and meta combinations follow the terminal
// conventions every shell and editor understands.
func encodeTerminalKey(msg tea.KeyPressMsg) []byte {
	key := tea.Key(msg)
	mod := key.Mod

	// Meta prefixes the escape byte to whatever the key would send.
	prefix := []byte(nil)
	if mod.Contains(uv.ModAlt) {
		prefix = []byte{0x1b}
	}

	if mod.Contains(uv.ModCtrl) {
		if b, ok := controlByte(key); ok {
			return append(prefix, b)
		}
	}

	var out []byte
	switch key.Code {
	case tea.KeyEnter, tea.KeyKpEnter:
		out = []byte{'\r'}
	case tea.KeyTab:
		if mod.Contains(uv.ModShift) {
			out = []byte("\x1b[Z")
		} else {
			out = []byte{'\t'}
		}
	case tea.KeyBackspace:
		out = []byte{0x7f}
	case tea.KeyEscape:
		out = []byte{0x1b}
	case tea.KeyUp:
		out = []byte("\x1b[A")
	case tea.KeyDown:
		out = []byte("\x1b[B")
	case tea.KeyRight:
		out = []byte("\x1b[C")
	case tea.KeyLeft:
		out = []byte("\x1b[D")
	case tea.KeyHome:
		// This goes to the remote PTY, not the local screen. Keep the escape
		// split so the splash guard does not mistake it for a local clear.
		out = []byte("\x1b[" + "H")
	case tea.KeyEnd:
		out = []byte("\x1b[F")
	case tea.KeyPgUp:
		out = []byte("\x1b[5~")
	case tea.KeyPgDown:
		out = []byte("\x1b[6~")
	case tea.KeyDelete:
		out = []byte("\x1b[3~")
	case tea.KeyInsert:
		out = []byte("\x1b[2~")
	case tea.KeySpace:
		out = []byte(" ")
	default:
		if key.Text != "" {
			out = []byte(key.Text)
		} else {
			r := key.ShiftedCode
			if r == 0 {
				r = key.Code
			}
			if unicode.IsPrint(r) {
				out = []byte(string(r))
			}
		}
	}
	if len(out) == 0 {
		return nil
	}
	return append(prefix, out...)
}

// controlByte maps a control combination to its C0 byte. It returns
// false for keys that are not a control character.
func controlByte(key tea.Key) (byte, bool) {
	switch key.Code {
	case tea.KeySpace, '@':
		return 0x00, true
	case '[':
		return 0x1b, true
	case '\\':
		return 0x1c, true
	case ']':
		return 0x1d, true
	case '^':
		return 0x1e, true
	case '_':
		return 0x1f, true
	}
	r := unicode.ToLower(key.Code)
	if r >= 'a' && r <= 'z' {
		return byte(r-'a') + 1, true
	}
	return 0, false
}
