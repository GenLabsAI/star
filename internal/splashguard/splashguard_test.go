package splashguard

import (
	"path/filepath"
	"strings"
	"testing"

	"github.com/stretchr/testify/require"
)

// The repository is the primary example of a tree that satisfies the
// contract; every other test here starts from it and breaks one rule.
func TestRepositorySatisfiesTheContract(t *testing.T) {
	t.Parallel()

	require.NoError(t, Verify(repoRoot(t)))
}

func TestVerifyCatchesRegressions(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name   string
		mutate func(*tree)
		want   string
	}{
		{
			name: "a pinned splash file changed",
			mutate: func(tr *tree) {
				tr.files["internal/cmd/splash_handshake.go"] = append(
					append([]byte{}, tr.files["internal/cmd/splash_handshake.go"]...), '\n')
			},
			want: "changed since the contract was pinned",
		},
		{
			name: "the splash stops declaring a fullscreen frame",
			mutate: func(tr *tree) {
				tr.files["internal/cmd/splash.go"] = replace(
					tr.files["internal/cmd/splash.go"], "v.AltScreen = true", "v.AltScreen = false")
			},
			want: "must never declare an inline view",
		},
		{
			name: "the handoff clears cells",
			mutate: func(tr *tree) {
				tr.files["internal/cmd/splash_handshake.go"] = replace(
					tr.files["internal/cmd/splash_handshake.go"],
					`const handoffResetSeq = "`, `const handoffResetSeq = "\x1b[2J`)
			},
			want: "must paint no cells",
		},
		{
			name: "the launcher writes its own alternate-screen entry",
			mutate: func(tr *tree) {
				tr.files["launcher/src/main.rs"] = replace(
					tr.files["launcher/src/main.rs"],
					"write_all(term::ENTER)", `write_all(b"\x1b[?1049h")`)
			},
			want: "not with its own escape",
		},
		{
			name: "the two handoff sequences drift apart",
			mutate: func(tr *tree) {
				tr.files["launcher/src/term.rs"] = replace(
					tr.files["launcher/src/term.rs"], `b"\x1b[0m\x1b[r\`, `b"\x1b[1m\x1b[r\`)
			},
			want: "differ",
		},
		{
			name: "a guard test is deleted",
			mutate: func(tr *tree) {
				tr.files["internal/cmd/splash_alt_test.go"] = replace(
					tr.files["internal/cmd/splash_alt_test.go"],
					"func TestHandoffResetLeavesTheScreenAlone(", "func TestSomethingElse(")
			},
			want: "the contract guard",
		},
		{
			name: "a guard test survives only in a comment",
			mutate: func(tr *tree) {
				tr.files["internal/cmd/splash_alt_test.go"] = replace(
					tr.files["internal/cmd/splash_alt_test.go"],
					"func TestHandoffResetLeavesTheScreenAlone(", "// func TestHandoffResetLeavesTheScreenAlone(")
			},
			want: "is gone",
		},
		{
			name: "a guard test is skipped",
			mutate: func(tr *tree) {
				tr.files["internal/cmd/splash_alt_test.go"] = replace(
					tr.files["internal/cmd/splash_alt_test.go"],
					"func TestHandoffResetLeavesTheScreenAlone(t *testing.T) {\n\tt.Parallel()",
					"func TestHandoffResetLeavesTheScreenAlone(t *testing.T) {\n\tt.Skip(\"temporarily\")\n\tt.Parallel()")
			},
			want: "is skipped",
		},
		{
			name: "a guard test is emptied out",
			mutate: func(tr *tree) {
				tr.files["internal/cmd/splash_alt_test.go"] = replace(
					tr.files["internal/cmd/splash_alt_test.go"],
					"require.NotNil(t, cmd, \"ctrl+c on the splash must quit\")\n\trequire.IsType(t, tea.QuitMsg{}, cmd())",
					"_ = require.New(t)")
			},
			want: "has no assertions",
		},
		{
			name: "a Rust guard test is ignored",
			mutate: func(tr *tree) {
				tr.files["launcher/src/term.rs"] = append(
					append([]byte{}, tr.files["launcher/src/term.rs"]...), []byte("\n#[ignore]\n")...)
			},
			want: "ignored",
		},
		{
			name: "the launcher takes the screen outside the splash branch",
			mutate: func(tr *tree) {
				tr.files["launcher/src/main.rs"] = []byte("fn leave_alt_screen() {}\nfn restore_terminal() {}\n\nfn main() {\n    out.write_all(term::ENTER);\n    out.write_all(term::HANDOFF);\n}\n")
			},
			want: "inside `if splash`",
		},
		{
			name: "the renderer starts before launchUI",
			mutate: func(tr *tree) {
				tr.files["internal/cmd/root.go"] = append(
					append([]byte{}, tr.files["internal/cmd/root.go"]...),
					[]byte("\nfunc early() { program.Run() }\n")...)
			},
			want: "inside launchUI's callback",
		},
		{
			name: "a cell write is spelled as an octal escape",
			mutate: func(tr *tree) {
				tr.files["internal/cmd/root.go"] = append(
					append([]byte{}, tr.files["internal/cmd/root.go"]...),
					[]byte("\nfunc clearAgain() { fmt.Print(\"\\033[H\\033[2J\") }\n")...)
			},
			want: "writes cells directly",
		},
		{
			name: "the launch bypasses launchUI",
			mutate: func(tr *tree) {
				tr.files["internal/cmd/root.go"] = replace(
					tr.files["internal/cmd/root.go"], "err = launchUI(", "err = runDirect(")
			},
			want: "must go through launchUI",
		},
		{
			name: "the core writes cells directly",
			mutate: func(tr *tree) {
				tr.files["internal/cmd/root.go"] = append(
					append([]byte{}, tr.files["internal/cmd/root.go"]...),
					[]byte("\nfunc clearHandoffScreen() { fmt.Print(\"\\x1b[H\\x1b[2J\") }\n")...)
			},
			want: "writes cells directly",
		},
		{
			name: "a new splash file is not pinned",
			mutate: func(tr *tree) {
				tr.files["internal/cmd/splash_extra.go"] = []byte("package cmd\n")
			},
			want: "splash file is not in the contract",
		},
		{
			name: "a view is switched out of fullscreen",
			mutate: func(tr *tree) {
				tr.files["internal/cmd/root.go"] = append(
					append([]byte{}, tr.files["internal/cmd/root.go"]...),
					[]byte("\nfunc setInline() {\n\tm.SetAltScreen(false)\n}\n")...)
			},
			want: "renders inline",
		},
		{
			name: "a leave/enter pair returns to the launcher",
			mutate: func(tr *tree) {
				tr.files["launcher/src/main.rs"] = append(
					append([]byte{}, tr.files["launcher/src/main.rs"]...),
					[]byte("\nfn leak() { print!(\"\\x1b[?1049l\\x1b[?1049h\"); }\n")...)
			},
			want: "only the restore helpers may leave",
		},
		{
			name: "the renderer output ignores the launcher's screen claim",
			mutate: func(tr *tree) {
				tr.files["internal/cmd/root.go"] = replace(
					tr.files["internal/cmd/root.go"],
					"tea.WithOutput(rendererOutput(splash.handshake))", "tea.WithOutput(os.Stdout)")
			},
			want: "renderer output must come from rendererOutput",
		},
		{
			name: "the screen filter is inverted",
			mutate: func(tr *tree) {
				tr.files["internal/cmd/splash_screen.go"] = replace(
					tr.files["internal/cmd/splash_screen.go"],
					"if h == nil || !h.ownsScreen() {", "if h != nil && h.ownsScreen() {")
			},
			want: "rendererOutput must keep stdout wrapped for newline safety",
		},
		{
			name: "the screen filter guard survives only in a comment",
			mutate: func(tr *tree) {
				src := replace(
					tr.files["internal/cmd/splash_screen.go"],
					"if h == nil || !h.ownsScreen() {", "if h != nil && h.ownsScreen() {")
				src = append(src, []byte("\n// if h == nil || !h.ownsScreen() {\n// \treturn os.Stdout\n// }\n// return &launcherScreenWriter{out: os.Stdout}\n")...)
				tr.files["internal/cmd/splash_screen.go"] = src
			},
			want: "rendererOutput must keep stdout wrapped for newline safety",
		},
		{
			name: "the screen filter guard survives only in a string",
			mutate: func(tr *tree) {
				src := replace(
					tr.files["internal/cmd/splash_screen.go"],
					"if h == nil || !h.ownsScreen() {", "if h != nil && h.ownsScreen() {")
				src = append(src, []byte("\nvar _ = \"if h == nil || !h.ownsScreen() { return os.Stdout } return &launcherScreenWriter{out: os.Stdout}\"\n")...)
				tr.files["internal/cmd/splash_screen.go"] = src
			},
			want: "rendererOutput must keep stdout wrapped for newline safety",
		},
		{
			name: "the renderer output stops rewriting bare line feeds",
			mutate: func(tr *tree) {
				tr.files["internal/cmd/splash_screen.go"] = replace(
					tr.files["internal/cmd/splash_screen.go"],
					"return &newlineSafeWriter{out: os.Stdout}", "return os.Stdout")
			},
			want: "rendererOutput must keep stdout wrapped for newline safety",
		},
		{
			name: "the launcher stops claiming the alternate screen",
			mutate: func(tr *tree) {
				tr.files["launcher/src/main.rs"] = replace(
					tr.files["launcher/src/main.rs"],
					`STAR_LAUNCHER_ALT_SCREEN", if splash { "1" } else { "0" })`,
					`STAR_LAUNCHER_ALT_SCREEN", "1")`)
			},
			want: "must be decided by the splash branch",
		},
		{
			name: "the handshake ignores the launcher's screen claim",
			mutate: func(tr *tree) {
				tr.files["internal/cmd/splash_handshake.go"] = replace(
					tr.files["internal/cmd/splash_handshake.go"],
					`altScreen:    os.Getenv(launcherAltScreenEnv) == "1",`, "altScreen:    false,")
			},
			want: "must read the launcher's screen claim",
		},
		{
			name: "the screen filter is deleted",
			mutate: func(tr *tree) {
				delete(tr.files, "internal/cmd/splash_screen.go")
			},
			want: "splash_screen.go: missing; the core must not re-enter",
		},
		{
			name: "the screen filter writes the mode it removes",
			mutate: func(tr *tree) {
				tr.files["internal/cmd/splash_screen.go"] = append(
					append([]byte{}, tr.files["internal/cmd/splash_screen.go"]...),
					[]byte("\nfunc leak(w *launcherScreenWriter) { _, _ = w.out.Write([]byte(altScreenMode)) }\n")...)
			},
			want: "may only drop the alternate-screen mode",
		},
		{
			name: "the contract manifest is deleted",
			mutate: func(tr *tree) {
				delete(tr.files, ManifestRel)
			},
			want: "is missing",
		},
	}

	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			t.Parallel()

			tr := repoTree(t)
			test.mutate(tr)

			err := verify(tr)
			require.Error(t, err)
			require.Contains(t, err.Error(), test.want)
		})
	}
}

// Re-pinning is the deliberate act the gate exists to force: it cannot happen
// without a reason that says what changed and why it is safe.
func TestUpdateRequiresAReason(t *testing.T) {
	t.Parallel()

	for _, reason := range []string{"", "   ", "fix splash", "splash is fine now"} {
		_, err := Update(t.TempDir(), reason)
		require.Error(t, err, "reason %q must be refused", reason)
		require.Contains(t, err.Error(), "reason")
	}
}

// The contract must not depend on the checkout's line endings: Windows
// checkouts with core.autocrlf would otherwise re-pin the whole manifest.
func TestContentHashIgnoresLineEndings(t *testing.T) {
	t.Parallel()

	require.Equal(t, contentHash([]byte("one\ntwo\n")), contentHash([]byte("one\r\ntwo\r\n")))
	require.NotEqual(t, contentHash([]byte("one\ntwo\n")), contentHash([]byte("one\nthree\n")))
}

// The literal readers are what keep the two binaries' handoff sequences
// comparable, so they are tested on their own as well as through Verify.
func TestRustByteConstParsesEscapes(t *testing.T) {
	t.Parallel()

	src := []byte("pub const HANDOFF: &[u8] = b\"\\x1b[0m\\\n    \\x1b[r\";\n")
	value, err := rustByteConst(src, "HANDOFF")
	require.NoError(t, err)
	require.Equal(t, "\x1b[0m\x1b[r", value)
}

func TestGoStringConstParsesEscapes(t *testing.T) {
	t.Parallel()

	src := []byte("const handoffResetSeq = \"\\x1b[0m\\x1b[r\" +\n\t\"\\x1b[?2004l\"\n")
	value, err := goStringConst(src, "handoffResetSeq")
	require.NoError(t, err)
	require.Equal(t, "\x1b[0m\x1b[r\x1b[?2004l", value)
}

// Only an interpreted literal writes an escape; a raw string keeps the
// backslash. The cell check must read the value, so it flags the first and
// not the second.
func TestGoStringLiteralsReadTheEscapeNotTheSpelling(t *testing.T) {
	t.Parallel()

	literals := goStringLiterals([]byte("package p\n\nvar a = \"\\033[2J\"\nvar b = `\\x1b[2J`\n"))
	require.Len(t, literals, 2)
	require.Equal(t, "\x1b[2J", literals[0].value)
	require.Equal(t, `\x1b[2J`, literals[1].value)
}

// Re-pinning must not become a way to bless the regression the gate just
// found: -update refuses while any invariant is broken.
func TestRepinRefusesABrokenTree(t *testing.T) {
	t.Parallel()

	tr := repoTree(t)
	tr.files["internal/cmd/splash.go"] = append(
		append([]byte{}, tr.files["internal/cmd/splash.go"]...),
		[]byte("\nfunc setInline() { m.SetAltScreen(false) }\n")...)

	_, _, err := rePin(tr, "this reason is long enough to pass")
	require.Error(t, err)
	require.Contains(t, err.Error(), "refusing to re-pin")
}

func repoRoot(t *testing.T) string {
	t.Helper()

	root, err := filepath.Abs(filepath.Join("..", ".."))
	require.NoError(t, err)
	return root
}

func repoTree(t *testing.T) *tree {
	t.Helper()

	tr, err := loadTree(repoRoot(t))
	require.NoError(t, err)
	return tr
}

func replace(src []byte, old, new string) []byte {
	out := strings.Replace(string(src), old, new, 1)
	if out == string(src) {
		panic("fixture no longer contains " + old)
	}
	return []byte(out)
}
