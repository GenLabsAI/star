package model

import (
	"io"
	"strings"
	"testing"

	tea "charm.land/bubbletea/v2"
	"github.com/charmbracelet/crush/internal/ui/common"
	"github.com/charmbracelet/crush/internal/ui/styles"
	uv "github.com/charmbracelet/ultraviolet"
	"github.com/charmbracelet/x/ansi"
	"github.com/stretchr/testify/require"
)

// fakeTermConn is an in-memory TerminalConn.
type fakeTermConn struct {
	chunks  [][]byte
	writes  [][]byte
	resizes [][2]int
	closes  int
}

func (f *fakeTermConn) Read() ([]byte, error) {
	if len(f.chunks) == 0 {
		return nil, io.EOF
	}
	chunk := f.chunks[0]
	f.chunks = f.chunks[1:]
	return chunk, nil
}

func (f *fakeTermConn) Write(p []byte) (int, error) {
	f.writes = append(f.writes, append([]byte(nil), p...))
	return len(p), nil
}

func (f *fakeTermConn) Resize(cols, rows int) error {
	f.resizes = append(f.resizes, [2]int{cols, rows})
	return nil
}

func (f *fakeTermConn) Close() error {
	f.closes++
	return nil
}

func testCommon() *common.Common {
	sty := styles.CharmtonePantera()
	return &common.Common{Styles: &sty}
}

func TestCloudTerminalDataRenders(t *testing.T) {
	conn := &fakeTermConn{chunks: [][]byte{[]byte("hello from the cloud\r\n")}}
	term := NewCloudTerminal(testCommon(), conn, "deca-1", "run-123")

	handled, cmd := term.HandleMsg(term.ReadCmd()())
	require.True(t, handled)
	require.NotNil(t, cmd, "a data message must ask for the next read")
	require.Contains(t, ansi.Strip(term.emu.Render()), "hello from the cloud")
	require.True(t, term.Active())

	// Drawing the pane must not panic and must put the run id on screen.
	scr := uv.NewScreenBuffer(80, 24)
	term.Draw(&scr, uv.Rect(0, 0, 80, 24))
	require.Contains(t, ansi.Strip(scr.String()), "run-123")
}

func TestCloudTerminalReadEOFCloses(t *testing.T) {
	conn := &fakeTermConn{}
	term := NewCloudTerminal(testCommon(), conn, "deca-1", "run-1")
	handled, cmd := term.HandleMsg(term.ReadCmd()())
	require.True(t, handled)
	require.Nil(t, cmd)
	require.False(t, term.Active())
}

func TestCloudTerminalConnectErrorShowsLine(t *testing.T) {
	conn := &fakeTermConn{}
	term := NewCloudTerminal(testCommon(), conn, "deca-1", "run-1")
	term.ConnectError(io.ErrUnexpectedEOF)
	scr := uv.NewScreenBuffer(80, 24)
	term.Draw(&scr, uv.Rect(0, 0, 80, 24))
	require.Contains(t, ansi.Strip(scr.String()), "unexpected EOF")
}

func TestCloudTerminalEncodeKeys(t *testing.T) {
	tests := []struct {
		name string
		msg  tea.KeyPressMsg
		want string
	}{
		{"text", tea.KeyPressMsg{Text: "ls", Code: 'l'}, "ls"},
		{"enter", tea.KeyPressMsg{Code: tea.KeyEnter}, "\r"},
		{"tab", tea.KeyPressMsg{Code: tea.KeyTab}, "\t"},
		{"shift+tab", tea.KeyPressMsg{Code: tea.KeyTab, Mod: uv.ModShift}, "\x1b[Z"},
		{"backspace", tea.KeyPressMsg{Code: tea.KeyBackspace}, "\x7f"},
		{"escape", tea.KeyPressMsg{Code: tea.KeyEscape}, "\x1b"},
		{"up", tea.KeyPressMsg{Code: tea.KeyUp}, "\x1b[A"},
		{"down", tea.KeyPressMsg{Code: tea.KeyDown}, "\x1b[B"},
		{"right", tea.KeyPressMsg{Code: tea.KeyRight}, "\x1b[C"},
		{"left", tea.KeyPressMsg{Code: tea.KeyLeft}, "\x1b[D"},
		{"home", tea.KeyPressMsg{Code: tea.KeyHome}, "\x1b[H"},
		{"end", tea.KeyPressMsg{Code: tea.KeyEnd}, "\x1b[F"},
		{"pgup", tea.KeyPressMsg{Code: tea.KeyPgUp}, "\x1b[5~"},
		{"pgdown", tea.KeyPressMsg{Code: tea.KeyPgDown}, "\x1b[6~"},
		{"delete", tea.KeyPressMsg{Code: tea.KeyDelete}, "\x1b[3~"},
		{"insert", tea.KeyPressMsg{Code: tea.KeyInsert}, "\x1b[2~"},
		{"ctrl+a", tea.KeyPressMsg{Code: 'a', Mod: uv.ModCtrl}, "\x01"},
		{"ctrl+c", tea.KeyPressMsg{Code: 'c', Mod: uv.ModCtrl}, "\x03"},
		{"ctrl+z", tea.KeyPressMsg{Code: 'z', Mod: uv.ModCtrl}, "\x1a"},
		{"ctrl+space", tea.KeyPressMsg{Code: tea.KeySpace, Mod: uv.ModCtrl}, "\x00"},
		{"alt+x", tea.KeyPressMsg{Text: "x", Code: 'x', Mod: uv.ModAlt}, "\x1bx"},
		{"alt+enter", tea.KeyPressMsg{Code: tea.KeyEnter, Mod: uv.ModAlt}, "\x1b\r"},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			require.Equal(t, tc.want, string(encodeTerminalKey(tc.msg)))
		})
	}
}

func TestCloudTerminalKeyWritesToConn(t *testing.T) {
	conn := &fakeTermConn{}
	term := NewCloudTerminal(testCommon(), conn, "deca-1", "run-1")
	handled, _ := term.HandleMsg(tea.KeyPressMsg{Text: "l", Code: 'l'})
	require.True(t, handled)
	require.Len(t, conn.writes, 1)
	require.Equal(t, "l", string(conn.writes[0]))
}

func TestCloudTerminalResizeClamps(t *testing.T) {
	conn := &fakeTermConn{}
	term := NewCloudTerminal(testCommon(), conn, "deca-1", "run-1")

	term.Resize(1, 1)()
	require.Equal(t, [][2]int{{cloudTerminalMinCols, cloudTerminalMinRows}}, conn.resizes)
	require.Equal(t, cloudTerminalMinCols, term.emu.Width())
	require.Equal(t, cloudTerminalMinRows, term.emu.Height())

	// A normal pane reserves three rows for the chrome.
	term.Resize(100, 40)()
	require.Equal(t, [2]int{100, 40 - cloudTerminalChrome}, conn.resizes[1])
	require.Equal(t, 100, term.emu.Width())
	require.Equal(t, 40-cloudTerminalChrome, term.emu.Height())
}

func TestCloudTerminalCloseOnce(t *testing.T) {
	conn := &fakeTermConn{}
	term := NewCloudTerminal(testCommon(), conn, "deca-1", "run-1")
	term.Close()
	term.Close()
	require.Equal(t, 1, conn.closes)
	require.False(t, term.Active())
}

func TestCloudTerminalIgnoresForeignMessages(t *testing.T) {
	conn := &fakeTermConn{}
	term := NewCloudTerminal(testCommon(), conn, "deca-1", "run-1")
	other := NewCloudTerminal(testCommon(), conn, "deca-2", "run-2")
	handled, cmd := term.HandleMsg(cloudTerminalDataMsg{term: other, data: []byte("x")})
	require.False(t, handled)
	require.Nil(t, cmd)
	require.False(t, strings.Contains(ansi.Strip(term.emu.Render()), "x"))
}
