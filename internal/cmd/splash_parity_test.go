package cmd

import (
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"

	"github.com/stretchr/testify/require"
)

// The launcher and the core both write the handoff reset, and either binary can
// be older than the other after an in-place update: a new core runs behind a
// launcher from any earlier release, and a new launcher can start an old core.
// The two constants are maintained in different languages, so this is the only
// thing that keeps them from drifting apart.
func TestHandoffResetMatchesTheLauncher(t *testing.T) {
	t.Parallel()

	source, err := os.ReadFile(filepath.Join("..", "..", "launcher", "src", "term.rs"))
	require.NoError(t, err, "the launcher source is part of this repository")

	const marker = `pub const HANDOFF: &[u8] = b"`
	start := strings.Index(string(source), marker)
	require.GreaterOrEqual(t, start, 0, "launcher/src/term.rs no longer defines HANDOFF")

	literal := string(source)[start+len(marker):]
	end := strings.Index(literal, `";`)
	require.GreaterOrEqual(t, end, 0, "the HANDOFF literal is unterminated")
	literal = literal[:end]

	// A backslash at the end of a line continues the literal on the next one,
	// without the newline or the indentation that follows it.
	lines := strings.Split(literal, "\\\n")
	var joined strings.Builder
	for i, line := range lines {
		if i > 0 {
			line = strings.TrimLeft(line, " \t")
		}
		joined.WriteString(line)
	}

	var want []byte
	body := joined.String()
	for i := 0; i < len(body); i++ {
		if body[i] != '\\' {
			want = append(want, body[i])
			continue
		}
		i++
		require.Less(t, i, len(body), "trailing backslash in the HANDOFF literal")
		switch body[i] {
		case 'x':
			require.LessOrEqual(t, i+2, len(body)-1, "truncated hex escape in HANDOFF")
			value, err := strconv.ParseUint(body[i+1:i+3], 16, 8)
			require.NoError(t, err)
			want = append(want, byte(value))
			i += 2
		case 'n':
			want = append(want, '\n')
		case 'r':
			want = append(want, '\r')
		case 't':
			want = append(want, '\t')
		case '0':
			want = append(want, 0)
		case '\\':
			want = append(want, '\\')
		case '"':
			want = append(want, '"')
		default:
			t.Fatalf("unsupported escape \\%c in the HANDOFF literal", body[i])
		}
	}

	require.Equal(t, handoffResetSeq, string(want),
		"the launcher and the core must hand the terminal over in the same state")
}
