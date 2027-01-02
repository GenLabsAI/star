package cmd

import (
	"bytes"
	"io"
	"testing"

	"github.com/stretchr/testify/require"
)

func TestNewlineSafeWriterReplacesBareLineFeedsWithIndex(t *testing.T) {
	t.Parallel()

	var out bytes.Buffer
	w := &newlineSafeWriter{out: &out}

	n, err := w.Write([]byte("a\nb\n\nc\r\nd\r\n\ne"))
	require.NoError(t, err)
	require.Equal(t, 13, n)
	require.Equal(t, "a\x1bDb\x1bD\x1bDc\r\nd\r\n\x1bDe", out.String())
}

func TestNewlineSafeWriterLeavesLineFeedsInEscapeStringsAlone(t *testing.T) {
	t.Parallel()

	const in = "a\n" +
		"\x1b]2;t\ntitle\x07" +
		"b\n" +
		"\x1b]8;;https://example.invalid/a\nb\x1b\\link\x1b]8;;\x1b\\" +
		"\x1b_Gx\ny\x1b\\" +
		"\x1b[?2026h" +
		"\nd\x1b[?2026l" +
		"\ne\r\nf"
	const want = "a\x1bD" +
		"\x1b]2;t\ntitle\x07" +
		"b\x1bD" +
		"\x1b]8;;https://example.invalid/a\nb\x1b\\link\x1b]8;;\x1b\\" +
		"\x1b_Gx\ny\x1b\\" +
		"\x1b[?2026h" +
		"\x1bDd\x1b[?2026l" +
		"\x1bDe\r\nf"

	var out bytes.Buffer
	w := &newlineSafeWriter{out: &out}
	_, err := w.Write([]byte(in))
	require.NoError(t, err)
	require.Equal(t, want, out.String())
}

func TestNewlineSafeWriterHandlesSplitSequences(t *testing.T) {
	t.Parallel()

	const in = "a\x1b]2;ti\ntle\x1b\\b\nc\r\nd\x1b[?2026h\ne\x1b[?25l\nf"
	const want = "a\x1b]2;ti\ntle\x1b\\b\x1bDc\r\nd\x1b[?2026h\x1bDe\x1b[?25l\x1bDf"

	var whole bytes.Buffer
	w := &newlineSafeWriter{out: &whole}
	_, err := w.Write([]byte(in))
	require.NoError(t, err)
	require.Equal(t, want, whole.String())

	var split bytes.Buffer
	w = &newlineSafeWriter{out: &split}
	for i := 0; i < len(in); i++ {
		_, err := w.Write([]byte{in[i]})
		require.NoError(t, err)
	}
	require.Equal(t, want, split.String())
}

func TestNewlineSafeWriterKeepsSplitLineFeedRunsIndex(t *testing.T) {
	t.Parallel()

	var out bytes.Buffer
	w := &newlineSafeWriter{out: &out}
	for _, part := range []string{"\n", "\n", "x\n", "\n"} {
		_, err := w.Write([]byte(part))
		require.NoError(t, err)
	}
	require.Equal(t, "\x1bD\x1bDx\x1bD\x1bD", out.String())
	require.NotContains(t, out.String(), "\n")
}

// A terminal or ConPTY that maps LF to CRLF must leave this output unchanged:
// the renderer no longer sends a bare LF outside an escape string, so the
// mapping has nothing to rewrite.
func TestNewlineSafeWriterOutputSurvivesLineFeedToCRLFMapping(t *testing.T) {
	t.Parallel()

	frame := "\x1b[?2026h\x1b[K\n\n\x1b[4D\x1b[38;2;1;2;3m▼ SYSADMIN MODE\x1b[0m\n" +
		"\x1b[?2026l\x1b]8;;https://example.invalid\x1b\\link\x1b]8;;\x1b\\\nend"

	var out bytes.Buffer
	w := &newlineSafeWriter{out: &out}
	_, err := w.Write([]byte(frame))
	require.NoError(t, err)

	got := out.Bytes()
	require.NotContains(t, string(got), "\n")
	require.Equal(t, got, bytes.ReplaceAll(got, []byte("\n"), []byte("\r\n")))
	require.Contains(t, string(got), "\x1bD\x1bD\x1b[4D\x1b[38;2;1;2;3m▼ SYSADMIN MODE")
}

func TestNewlineSafeWriterForwardsTermFile(t *testing.T) {
	t.Parallel()

	inner := &fakeTerminalFile{read: bytes.NewBufferString("input"), fd: 42}
	w := &newlineSafeWriter{out: inner}

	require.Equal(t, uintptr(42), w.Fd())
	buf := make([]byte, 5)
	n, err := w.Read(buf)
	require.NoError(t, err)
	require.Equal(t, "input", string(buf[:n]))

	_, err = w.Write([]byte("x"))
	require.NoError(t, err)
	require.Equal(t, "x", inner.written.String())

	require.NoError(t, w.Close())
	require.False(t, inner.closed)
}

func TestNewlineSafeWriterReportsShortWrite(t *testing.T) {
	t.Parallel()

	w := &newlineSafeWriter{out: shortWriter{}}
	_, err := w.Write([]byte("a\nb"))
	require.ErrorIs(t, err, io.ErrShortWrite)
}

type fakeTerminalFile struct {
	read    *bytes.Buffer
	written bytes.Buffer
	fd      uintptr
	closed  bool
}

func (f *fakeTerminalFile) Read(p []byte) (int, error)  { return f.read.Read(p) }
func (f *fakeTerminalFile) Write(p []byte) (int, error) { return f.written.Write(p) }
func (f *fakeTerminalFile) Close() error                { return nil }
func (f *fakeTerminalFile) Fd() uintptr                 { return f.fd }

type shortWriter struct{}

func (shortWriter) Write(p []byte) (int, error) { return 0, nil }

// A line feed at the bottom of a scrolling region is how Ultraviolet scrolls
// the screen. It must stay a line feed (rewritten to IND, which still
// scrolls); a cursor-down move would keep the cursor on the bottom row and
// leave old rows behind. Upstream crush writes the LF directly.
func TestNewlineSafeWriterLineFeedInScrollRegionScrolls(t *testing.T) {
	t.Parallel()

	var out bytes.Buffer
	w := &newlineSafeWriter{out: &out}
	_, err := w.Write([]byte("\x1b[4;15r\x1b[15;1H\n\x1b[1;24r"))
	require.NoError(t, err)
	require.Equal(t, "\x1b[4;15r\x1b[15;1H\x1bD\x1b[1;24r", out.String())
	require.NotContains(t, out.String(), "\x1b[B")
}
