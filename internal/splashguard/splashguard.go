// Package splashguard enforces the splash and launcher/core handoff contract.
//
// The splash has regressed repeatedly, and in the same ways: ghost STARs,
// stale cells after a terminal restored a saved buffer, the UI drawn off its
// layout, a small glyph reappearing above the wordmark, and the splash erasing
// one-shot output. Every one of those has been fixed at least once and come
// back, usually because a change that looked harmless in one binary broke a
// rule the other one depends on.
//
// This package is the mechanical part of that memory. It pins the files that
// implement the contract, checks the invariants that do not depend on a
// revision, and refuses to re-pin a tree that still breaks one of them. The
// prose lives in launcher/SPLASH_REGRESSIONS.md; the rules agents keep
// forgetting are here.
package splashguard

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"go/ast"
	"go/format"
	"go/parser"
	"go/scanner"
	"go/token"
	"io/fs"
	"os"
	"path"
	"path/filepath"
	"regexp"
	"sort"
	"strconv"
	"strings"
)

// ManifestRel is the committed baseline of the contract: one SHA-256 per
// pinned file, plus the reason it was last re-pinned.
const ManifestRel = "launcher/splash_contract.json"

const manifestVersion = 1

// Ritual is what every contract failure tells the reader to do.
const Ritual = `The splash and the launcher/core handoff have regressed repeatedly: ghost
STARs, stale cells, the UI drawn off its layout, and one-shot output erased by
the splash. launcher/SPLASH_REGRESSIONS.md records why each rule here exists.
Read it before changing anything in this area.

If the change is deliberate and keeps every invariant above, re-pin it:

    go run ./tools/splashguard -update -reason "what changed and why it cannot bring a splash bug back"

Re-pinning needs a reason, and is refused while an invariant is broken. Never
weaken or delete a guard test to get past this: the tests named in
internal/splashguard/splashguard.go are the contract.`

// filePin is one file the splash contract depends on.
type filePin struct {
	path string
	why  string
}

// pinnedFiles is the splash contract surface. Adding a splash file means
// adding it here; editing one of these files means re-pinning the contract
// deliberately, with a reason.
var pinnedFiles = []filePin{
	{"launcher/src/main.rs", "it decides when the splash owns the screen and writes the handoff"},
	{"launcher/src/splash.rs", "it paints every splash frame"},
	{"launcher/src/term.rs", "it holds the only alternate-screen entry and the handoff sequence"},
	{"launcher/src/handshake.rs", "it is the launcher half of the launcher/core handoff"},
	{"internal/cmd/splash.go", "it declares the core's first fullscreen view and swaps in the UI"},
	{"internal/cmd/splash_launch.go", "it fixes the launch order: release, workspace, mode reset, renderer"},
	{"internal/cmd/splash_handshake.go", "it holds the core's handoff and interrupt sequences"},
	{"internal/cmd/splash_screen.go", "it keeps the core from re-entering the alternate screen the launcher owns and rewrites bare line feeds to cursor-down moves"},
	{"internal/cmd/splash_screen_test.go", "it guards the redundant alternate-screen suppression"},
	{"internal/cmd/splash_alt_test.go", "it guards the handoff sequences and the fullscreen view"},
	{"internal/cmd/splash_launch_test.go", "it guards the launch order and the interrupt path"},
	{"internal/cmd/splash_parity_test.go", "it keeps both binaries' handoff sequences identical"},
	{"internal/cmd/splash_contract_test.go", "it is this gate inside the core's test run"},
	{"internal/ui/model/resize_repaint_test.go", "it guards the full repaint that erases a restored alt screen"},
	{"internal/splashguard/splashguard.go", "it is the contract gate itself"},
	{"internal/splashguard/splashguard_test.go", "it proves each rule still fires"},
	{"tools/splashguard/main.go", "it is the command that checks and re-pins the contract"},
}

// guardTest is a test that is part of the contract. Losing one of these is a
// contract break even if every other file is unchanged.
type guardTest struct {
	file     string
	contains []string
}

// guardTests names the tests an agent must not delete, rename or skip. They
// are the executable half of launcher/SPLASH_REGRESSIONS.md.
var guardTests = []guardTest{
	{"internal/cmd/splash_alt_test.go", []string{
		"func TestSplashModelQuitsOnCtrlC(",
		"func TestSplashModelAlwaysDeclaresAltScreen(",
		"func TestHandoffResetLeavesTheScreenAlone(",
		"func TestInterruptRestoreLeavesTheAltScreen(",
	}},
	{"internal/cmd/splash_launch_test.go", []string{
		"func TestLaunchUIWaitsForTheWorkspace(",
		"func TestLaunchUIResetsTheModesBeforeTheRenderer(",
		"func TestLaunchUIInterruptedBeforeTheWorkspace(",
		"func TestLaunchUIInterruptedDuringTheSplashRestoresTheTerminal(",
	}},
	{"internal/cmd/splash_parity_test.go", []string{
		"func TestHandoffResetMatchesTheLauncher(",
	}},
	{"internal/cmd/splash_screen_test.go", []string{
		"func TestRendererOutputDropsTheHandoffAltScreenEntry(",
		"func TestRendererOutputDropsEveryEntryBeforeALeave(",
		"func TestRendererOutputForwardsALeaveAndTheEnterAfterIt(",
		"func TestRendererOutputDropsASplitAltScreenEntry(",
		"func TestRendererOutputForwardsOtherEscapes(",
		"func TestRendererOutputUsesTheFilterOnlyForALauncherOwnedScreen(",
		"func TestLauncherHandshakeReadsTheScreenOwnership(",
	}},
	{"internal/ui/model/resize_repaint_test.go", []string{
		"func TestFirstSizeErasesTheWholeScreen(",
		"func TestEveryViewIsFullscreen(",
	}},
	{"launcher/src/term.rs", []string{
		"fn only_enter_takes_the_alternate_screen(",
		"fn handoff_paints_nothing_and_moves_no_cursor(",
		"fn handoff_resets_every_mode_it_can_meet(",
		"fn handoff_leaves_the_kitty_keyboard_stack_alone(",
	}},
	{"launcher/src/splash.rs", []string{
		"fn first_frame_clears_a_stale_screen(",
		"fn late_stale_restore_is_erased_at_any_time(",
		"fn every_frame_is_a_full_repaint(",
		"fn light_sweep_is_centred_on_the_wordmark(",
		"fn no_glyph_above_the_wordmark(",
		"fn never_uses_the_bottom_right_cell(",
	}},
}

// manifest is the committed baseline. It stores hashes only: the list of
// pinned files and the guard tests live in Go, so adding a pin is a code
// change and re-pinning is a hash change with a reason.
type manifest struct {
	Version int               `json:"version"`
	Note    string            `json:"note"`
	Files   map[string]string `json:"files"`
}

// tree is the part of a repository the contract is checked against.
type tree struct {
	files map[string][]byte
}

// Verify checks the splash contract at root. It returns a *ContractError when
// the tree needs a deliberate re-pin, and any other error when the tree
// cannot be read.
func Verify(root string) error {
	tr, err := loadTree(root)
	if err != nil {
		return err
	}
	return verify(tr)
}

// Update re-pins the contract at root after a deliberate change. It refuses to
// run without a reason, and refuses to write hashes for a tree that still
// breaks an invariant. It returns the pinned files whose hash changed.
func Update(root, reason string) ([]string, error) {
	reason = strings.TrimSpace(reason)
	if err := validateReason(reason); err != nil {
		return nil, err
	}

	tr, err := loadTree(root)
	if err != nil {
		return nil, err
	}

	changed, encoded, err := rePin(tr, reason)
	if err != nil {
		return nil, err
	}
	if err := os.WriteFile(filepath.Join(root, ManifestRel), encoded, 0o644); err != nil {
		return nil, fmt.Errorf("write %s: %w", ManifestRel, err)
	}
	return changed, nil
}

// rePin computes the next manifest and verifies the tree against it. It
// deliberately writes nothing: the caller must own the tree it was given, and
// the manifest is only written after the new hashes describe a tree that still
// satisfies every rule. Without that check, -update would bless the very
// regression the gate exists to catch.
func rePin(tr *tree, reason string) ([]string, []byte, error) {
	previous, previousErr := decodeManifest(tr)

	files := make(map[string]string, len(pinnedFiles))
	for _, pin := range pinnedFiles {
		data, ok := tr.files[pin.path]
		if !ok {
			return nil, nil, fmt.Errorf("cannot re-pin: %s is pinned but missing from the tree", pin.path)
		}
		files[pin.path] = contentHash(data)
	}

	next := manifest{Version: manifestVersion, Note: reason, Files: files}
	encoded, err := json.MarshalIndent(next, "", "  ")
	if err != nil {
		return nil, nil, err
	}
	encoded = append(encoded, '\n')
	tr.files[ManifestRel] = encoded
	if err := verify(tr); err != nil {
		return nil, nil, fmt.Errorf("refusing to re-pin: the tree still breaks an invariant\n\n%w", err)
	}

	var changed []string
	for _, pin := range pinnedFiles {
		if previousErr != nil || previous.Files[pin.path] != files[pin.path] {
			changed = append(changed, pin.path)
		}
	}
	return changed, encoded, nil
}

// RustByteConst returns the value of a `pub const NAME: &[u8] = b"..."` in
// the launcher's term.rs. The Go core and the Rust launcher maintain the
// handoff sequence in different languages, and this is how both the contract
// check and the parity test read the Rust half.
func RustByteConst(root, name string) (string, error) {
	data, err := os.ReadFile(filepath.Join(root, "launcher", "src", "term.rs"))
	if err != nil {
		return "", fmt.Errorf("read launcher/src/term.rs: %w", err)
	}
	return rustByteConst(data, name)
}

func validateReason(reason string) error {
	fields := strings.Fields(reason)
	if len(fields) < 3 || len(reason) < 20 {
		return fmt.Errorf("refusing to re-pin the splash contract without a reason: say what changed and why it cannot bring a splash bug back, in at least three words and twenty characters (got %q)", reason)
	}
	return nil
}

func verify(tr *tree) error {
	m, err := decodeManifest(tr)
	if err != nil {
		return err
	}

	var findings []string
	findings = append(findings, checkPins(tr, m)...)
	findings = append(findings, checkUnpinnedSplashFiles(tr)...)
	findings = append(findings, checkCoreAltScreen(tr)...)
	findings = append(findings, checkSplashView(tr)...)
	findings = append(findings, checkHandoff(tr)...)
	findings = append(findings, checkLauncher(tr)...)
	findings = append(findings, checkScreenOwnership(tr)...)
	findings = append(findings, checkWiring(tr)...)
	findings = append(findings, checkGuards(tr)...)
	if len(findings) == 0 {
		return nil
	}
	return &ContractError{Findings: findings}
}

// ContractError lists everything that needs a deliberate decision.
type ContractError struct {
	Findings []string
}

func (e *ContractError) Error() string {
	var b strings.Builder
	fmt.Fprintf(&b, "splash contract: %d problem(s)", len(e.Findings))
	for _, finding := range e.Findings {
		b.WriteString("\n\n  - ")
		b.WriteString(finding)
	}
	b.WriteString("\n\n")
	b.WriteString(Ritual)
	return b.String()
}

func decodeManifest(tr *tree) (manifest, error) {
	src, ok := tr.files[ManifestRel]
	if !ok {
		return manifest{}, fmt.Errorf("%s is missing; restore it from git, or create it with:\n\n    go run ./tools/splashguard -update -reason \"why the contract is being pinned\"", ManifestRel)
	}
	var m manifest
	if err := json.Unmarshal(src, &m); err != nil {
		return manifest{}, fmt.Errorf("%s is not valid JSON: %w", ManifestRel, err)
	}
	if m.Version != manifestVersion {
		return manifest{}, fmt.Errorf("%s has version %d, want %d", ManifestRel, m.Version, manifestVersion)
	}
	return m, nil
}

func checkPins(tr *tree, m manifest) []string {
	var findings []string
	pinned := make(map[string]bool, len(pinnedFiles))
	for _, pin := range pinnedFiles {
		pinned[pin.path] = true
	}

	for _, pin := range pinnedFiles {
		want, ok := m.Files[pin.path]
		if !ok {
			findings = append(findings, fmt.Sprintf("%s: pinned in code but has no hash in %s; run -update", pin.path, ManifestRel))
			continue
		}
		data, ok := tr.files[pin.path]
		if !ok {
			findings = append(findings, fmt.Sprintf("%s: pinned but missing from the tree", pin.path))
			continue
		}
		if contentHash(data) != want {
			findings = append(findings, fmt.Sprintf("%s: changed since the contract was pinned (%s)", pin.path, pin.why))
		}
	}

	var extras []string
	for file := range m.Files {
		if !pinned[file] {
			extras = append(extras, file)
		}
	}
	sort.Strings(extras)
	for _, file := range extras {
		findings = append(findings, fmt.Sprintf("%s: has a hash in %s but is not pinned in code; remove it with -update", file, ManifestRel))
	}
	return findings
}

// checkUnpinnedSplashFiles makes sure a new splash file cannot slip in
// unguarded just because nobody added it to the pin list.
func checkUnpinnedSplashFiles(tr *tree) []string {
	var findings []string
	pinned := make(map[string]bool, len(pinnedFiles))
	for _, pin := range pinnedFiles {
		pinned[pin.path] = true
	}
	for _, file := range sortedFiles(tr) {
		base := path.Base(file)
		isSplash := (strings.HasPrefix(file, "internal/cmd/") && strings.HasPrefix(base, "splash") && strings.HasSuffix(base, ".go")) ||
			(strings.HasPrefix(file, "launcher/src/") && strings.HasPrefix(base, "splash") && strings.HasSuffix(base, ".rs"))
		if isSplash && !pinned[file] {
			findings = append(findings, fmt.Sprintf("%s: splash file is not in the contract; add it to pinnedFiles in internal/splashguard/splashguard.go and run -update", file))
		}
	}
	return findings
}

var (
	altScreenOff  = regexp.MustCompile(`SetAltScreen\(\s*false\s*\)`)
	altScreenCall = regexp.MustCompile(`\.SetAltScreen\(`)
)

// checkCoreAltScreen keeps screen ownership in the two places that define it:
// the launcher opens the screen once, and the core only ever leaves it to
// restore an interrupted launch.
func checkCoreAltScreen(tr *tree) []string {
	var findings []string
	for _, file := range sortedFiles(tr) {
		if !strings.HasPrefix(file, "internal/") || !strings.HasSuffix(file, ".go") || strings.HasSuffix(file, "_test.go") {
			continue
		}
		// The checker quotes these sequences on purpose.
		if strings.HasPrefix(file, "internal/splashguard/") {
			continue
		}
		src := tr.files[file]
		for i, line := range strings.Split(string(src), "\n") {
			switch {
			case altScreenOff.MatchString(line):
				findings = append(findings, fmt.Sprintf("%s:%d: a view that stops being fullscreen mid-launch renders inline, anchored to a cursor the core never placed", file, i+1))
			case altScreenCall.MatchString(line) && file != "internal/cmd/splash.go":
				findings = append(findings, fmt.Sprintf("%s:%d: only the splash's transition to the UI may change the fullscreen flag", file, i+1))
			}
		}

		// Read the literals' values, not their spelling: `\x1b`, `\033` and
		// `\u001b` all write the same escape.
		for _, literal := range goStringLiterals(src) {
			switch {
			case strings.Contains(literal.value, "?1049h"):
				findings = append(findings, fmt.Sprintf("%s:%d: enters the alternate screen; only the launcher's term::ENTER does, and the core inherits the screen it opened", file, literal.line))
			case strings.Contains(literal.value, "?1049l") && file != "internal/cmd/splash_handshake.go":
				findings = append(findings, fmt.Sprintf("%s:%d: leaves the alternate screen; only restoreTerminalSeq may, for a launch that was interrupted", file, literal.line))
			case writesCells(literal.value):
				findings = append(findings, fmt.Sprintf("%s:%d: writes cells directly; the core never writes a cell outside its renderer (see SPLASH_REGRESSIONS.md section 5)", file, literal.line))
			case strings.Contains(literal.value, "\x1b[?25") && file != "internal/cmd/splash_handshake.go":
				findings = append(findings, fmt.Sprintf("%s:%d: changes cursor visibility; only the interrupt restore may", file, literal.line))
			}
		}
	}

	// The interrupt restore is the one place the core may leave the screen,
	// and it must do so exactly once.
	if src, ok := tr.files["internal/cmd/splash_handshake.go"]; ok {
		if n := strings.Count(string(src), "?1049l"); n != 1 {
			findings = append(findings, fmt.Sprintf("internal/cmd/splash_handshake.go: the interrupt restore must leave the alternate screen exactly once (found %d)", n))
		}
	}
	return findings
}

func writesCells(value string) bool {
	for _, sequence := range []string{"\x1b[2J", "\x1b[H", "\x1b[1;1H"} {
		if strings.Contains(value, sequence) {
			return true
		}
	}
	return false
}

// goFuncBody prints a Go function's body the way the parser formats it, with
// comments dropped and string literals blanked: a check on the result cannot
// be satisfied by text that is not code.
func goFuncBody(src []byte, name string) (string, bool) {
	fset := token.NewFileSet()
	file, err := parser.ParseFile(fset, "gate.go", src, 0)
	if err != nil {
		return "", false
	}
	for _, declaration := range file.Decls {
		fn, isFunc := declaration.(*ast.FuncDecl)
		if !isFunc || fn.Name.Name != name || fn.Body == nil {
			continue
		}
		// A program could paste the text this check looks for into a string
		// and keep the inverted code; only the code itself may match.
		ast.Inspect(fn.Body, func(node ast.Node) bool {
			if lit, isLit := node.(*ast.BasicLit); isLit && lit.Kind == token.STRING {
				lit.Value = `""`
			}
			return true
		})
		var out bytes.Buffer
		if err := format.Node(&out, fset, fn.Body); err != nil {
			return "", false
		}
		return out.String(), true
	}
	return "", false
}

// goStringLiteral is one decoded string literal and the line it starts on.
type goStringLiteral struct {
	value string
	line  int
}

// goStringLiterals decodes every string literal in a Go file, so the checks
// see the escape a literal writes rather than the way it was typed.
func goStringLiterals(src []byte) []goStringLiteral {
	fset := token.NewFileSet()
	file := fset.AddFile("", fset.Base(), len(src))
	var lexer scanner.Scanner
	lexer.Init(file, src, func(token.Position, string) {}, 0)

	var literals []goStringLiteral
	for {
		pos, tok, tokText := lexer.Scan()
		if tok == token.EOF {
			break
		}
		if tok != token.STRING {
			continue
		}
		value, err := strconv.Unquote(tokText)
		if err != nil {
			continue
		}
		literals = append(literals, goStringLiteral{value: value, line: file.Position(pos).Line})
	}
	return literals
}

// checkSplashView keeps the pre-handoff frame fullscreen. The frames users
// see after the handoff are the UI's, and their fullscreen flag is guarded by
// TestEveryViewIsFullscreen in internal/ui/model.
func checkSplashView(tr *tree) []string {
	src, ok := tr.files["internal/cmd/splash.go"]
	if !ok {
		return []string{"internal/cmd/splash.go: missing"}
	}
	if strings.Contains(string(src), "AltScreen = false") {
		return []string{"internal/cmd/splash.go: the splash must never declare an inline view; inline frames are anchored to a cursor the core did not place"}
	}
	return nil
}

// checkHandoff keeps the two handoff sequences in step and makes sure the
// handoff stays a mode reset: no screen change, no cell, no cursor.
func checkHandoff(tr *tree) []string {
	const rel = "internal/cmd/splash_handshake.go"
	src, ok := tr.files[rel]
	if !ok {
		return []string{rel + ": missing"}
	}

	var findings []string
	handoff, err := goStringConst(src, "handoffResetSeq")
	if err != nil {
		findings = append(findings, fmt.Sprintf("%s: handoffResetSeq %v; keep it a const of string literals so both binaries' sequences can be compared", rel, err))
		return findings
	}

	for _, bad := range []struct{ seq, why string }{
		{"\x1b[?1049", "must not leave or enter the alternate screen"},
		{"\x1b[2J", "must paint no cells"},
		{"\x1b[H", "must move no cursor"},
		{"\x1b[?25", "must not change cursor visibility"},
	} {
		if strings.Contains(handoff, bad.seq) {
			findings = append(findings, fmt.Sprintf("%s: the handoff %s", rel, bad.why))
		}
	}
	for _, want := range []string{
		"\x1b[0m", "\x1b[r",
		"\x1b[?1000l", "\x1b[?1002l", "\x1b[?1003l", "\x1b[?1006l",
		"\x1b[?1004l", "\x1b[?2004l",
	} {
		if !strings.Contains(handoff, want) {
			findings = append(findings, fmt.Sprintf("%s: the handoff reset is missing %q", rel, want))
		}
	}

	termSrc, ok := tr.files["launcher/src/term.rs"]
	if !ok {
		return append(findings, "launcher/src/term.rs: missing")
	}
	rustHandoff, err := rustByteConst(termSrc, "HANDOFF")
	if err != nil {
		findings = append(findings, fmt.Sprintf("launcher/src/term.rs: term::HANDOFF %v", err))
	} else {
		for _, bad := range []string{"\x1b[?1049", "\x1b[2J", "\x1b[H", "\x1b[?25"} {
			if strings.Contains(rustHandoff, bad) {
				findings = append(findings, "launcher/src/term.rs: term::HANDOFF must paint nothing, move no cursor and leave the alternate screen alone")
				break
			}
		}
		if rustHandoff != handoff {
			findings = append(findings, "launcher/src/term.rs: term::HANDOFF and handoffResetSeq differ; the two binaries must hand over in the same state")
		}
	}

	enter, err := rustByteConst(termSrc, "ENTER")
	if err != nil {
		findings = append(findings, fmt.Sprintf("launcher/src/term.rs: term::ENTER %v", err))
	} else {
		if n := strings.Count(enter, "?1049h"); n != 1 {
			findings = append(findings, fmt.Sprintf("launcher/src/term.rs: term::ENTER must take the alternate screen exactly once (found %d)", n))
		}
		if strings.Contains(enter, "?1049l") {
			findings = append(findings, "launcher/src/term.rs: term::ENTER must not leave the alternate screen")
		}
	}
	return findings
}

// checkLauncher keeps the launcher's screen changes where the contract says
// they are: one entry through term::ENTER, and a leave only in the helpers
// that restore the terminal after a failed or finished launch.
func checkLauncher(tr *tree) []string {
	const rel = "launcher/src/main.rs"
	src, ok := tr.files[rel]
	if !ok {
		return []string{rel + ": missing"}
	}
	text := string(src)

	var findings []string
	if n := strings.Count(text, "?1049h"); n > 0 {
		findings = append(findings, fmt.Sprintf("%s:%d: the launcher takes the alternate screen through term::ENTER, not with its own escape and not more than once", rel, lineOf(text, strings.Index(text, "?1049h"))))
	}

	// The screen belongs to the TUI. A one-shot command must not take it or
	// hand it over, so both writes stay inside a splash branch.
	var splashBlocks [][2]int
	for from := 0; from < len(text); {
		at := strings.Index(text[from:], "if splash {")
		if at < 0 {
			break
		}
		at += from
		open := at + strings.IndexByte(text[at:], '{')
		end, ok := rustBlockEnd(text, open)
		if !ok {
			break
		}
		splashBlocks = append(splashBlocks, [2]int{at, end})
		from = end
	}
	if len(splashBlocks) == 0 {
		findings = append(findings, fmt.Sprintf("%s: the launcher has no `if splash {` branch; a one-shot command must not take the screen", rel))
	}
	for _, use := range []string{"write_all(term::ENTER)", "write_all(term::HANDOFF)"} {
		if n := strings.Count(text, use); n != 1 {
			findings = append(findings, fmt.Sprintf("%s: %s must be written exactly once (found %d)", rel, use, n))
			continue
		}
		if at := strings.Index(text, use); !inAnySpan(splashBlocks, at) {
			findings = append(findings, fmt.Sprintf("%s:%d: %s must stay inside `if splash`; a one-shot command has no screen to take or hand over", rel, lineOf(text, at), use))
		}
	}

	// The launcher leaves the screen only to restore the terminal after a
	// failed or finished launch, and between two launches of an in-place
	// update (the relaunch loop in main). Nowhere else, and never as part of
	// the handoff.
	var allowed [][2]int
	for _, fn := range []string{"leave_alt_screen", "restore_terminal", "main"} {
		start, end, ok := rustFunctionBody(src, fn)
		if !ok {
			findings = append(findings, fmt.Sprintf("%s: the terminal restore helper `fn %s` is gone; a failed or interrupted launch must still hand the screen back", rel, fn))
			continue
		}
		allowed = append(allowed, [2]int{start, end})
	}

	for from := 0; from < len(text); {
		at := strings.Index(text[from:], "?1049l")
		if at < 0 {
			break
		}
		at += from
		if !inAnySpan(allowed, at) {
			findings = append(findings, fmt.Sprintf("%s:%d: only the restore helpers may leave the alternate screen; a leave/enter pair lets a terminal restore a stale buffer over the UI", rel, lineOf(text, at)))
		}
		from = at + len("?1049l")
	}

	// The TUI launcher tells the core that it already owns the alternate
	// screen, so the core does not ask for it again. Only the splash branch
	// may say so: a one-shot command has no screen to hand over.
	const claim = `STAR_LAUNCHER_ALT_SCREEN`
	if n := strings.Count(text, claim); n != 1 {
		findings = append(findings, fmt.Sprintf("%s: the launcher must set %s exactly once on the core's environment, so the core knows the screen is already open (found %d)", rel, claim, n))
	} else if !strings.Contains(text, claim+`", if splash { "1" } else { "0" })`) {
		findings = append(findings, fmt.Sprintf("%s: %s must be decided by the splash branch; a one-shot command has no screen to take or hand over", rel, claim))
	}
	return findings
}

// checkScreenOwnership keeps the core off the alternate screen the launcher
// already opened. A second entry is not a harmless no-op: Windows Terminal
// rebuilds the buffer at the size the window had at launch
// (microsoft/terminal#20820), so after a resize the core paints a current-size
// frame into a launch-size buffer, and xterm clears the screen on the way in,
// which wipes the splash in the middle of the handoff. Suppressing the mode
// change in the output filter keeps the renderer fullscreen without touching
// the terminal's screen.
func checkScreenOwnership(tr *tree) []string {
	const rel = "internal/cmd/splash_screen.go"
	src, ok := tr.files[rel]
	if !ok {
		return []string{rel + ": missing; the core must not re-enter the alternate screen the launcher already owns"}
	}
	text := string(src)

	var findings []string
	for _, want := range []string{
		"const launcherAltScreenEnv = \"STAR_LAUNCHER_ALT_SCREEN\"",
		"const altScreenMode = \"\\x1b[?1049\"",
		"var _ term.File = (*launcherScreenWriter)(nil)",
		"func (w *launcherScreenWriter) Write(",
		"case isAltScreenMode(rest):",
		"w.left = true",
		"if rest[len(altScreenMode)] == 'h' && !w.left {",
		"case isAltScreenPrefix(rest):",
		"func rendererOutput(h *launcherHandshake) io.Writer {",
		".ownsScreen()",
	} {
		if !strings.Contains(text, want) {
			findings = append(findings, fmt.Sprintf("%s: the redundant alternate-screen filter lost %q; it must keep dropping exactly those mode changes, and still look like a terminal to Bubble Tea", rel, want))
		}
	}
	// The filter is the exception, not the rule: a direct launch keeps
	// stdout. Read the parsed body, not the file text, so a guard that
	// survives only in a comment cannot satisfy the check. The release
	// workflow runs this gate but not the guard tests, so an inverted guard
	// would otherwise be blessed by a re-pin.
	if body, ok := goFuncBody(src, "rendererOutput"); !ok {
		findings = append(findings, rel+": rendererOutput is gone; the renderer's output must stay stdout unless the launcher owns the screen")
	} else if !strings.Contains(strings.Join(strings.Fields(body), " "), "if h == nil || !h.ownsScreen() { return &newlineSafeWriter{out: os.Stdout} } return &newlineSafeWriter{out: &launcherScreenWriter{out: os.Stdout}}") {
		findings = append(findings, rel+": rendererOutput must keep stdout wrapped for newline safety unless the launcher owns the screen, and apply the alt-screen filter otherwise; an inverted guard asks for a screen that is already open")
	}
	for i, line := range strings.Split(text, "\n") {
		if strings.Contains(line, "altScreenMode") && strings.Contains(line, "Write") {
			findings = append(findings, fmt.Sprintf("%s:%d: the filter may only drop the alternate-screen mode, never write it", rel, i+1))
		}
	}

	if handshake, ok := tr.files["internal/cmd/splash_handshake.go"]; !ok {
		findings = append(findings, "internal/cmd/splash_handshake.go: missing")
	} else if !strings.Contains(string(handshake), "os.Getenv(launcherAltScreenEnv) == \"1\"") {
		findings = append(findings, "internal/cmd/splash_handshake.go: the handshake must read the launcher's screen claim; otherwise the core takes a screen that is already open")
	}

	if root, ok := tr.files["internal/cmd/root.go"]; !ok {
		findings = append(findings, "internal/cmd/root.go: missing")
	} else {
		rootText := string(root)
		if n := strings.Count(rootText, "tea.WithOutput("); n != 1 {
			findings = append(findings, fmt.Sprintf("internal/cmd/root.go: the renderer must take its output from rendererOutput exactly once (found %d \"tea.WithOutput(\" calls); the filter only applies when the launcher owns the screen", n))
		} else if !strings.Contains(rootText, "tea.WithOutput(rendererOutput(splash.handshake))") {
			findings = append(findings, "internal/cmd/root.go: the renderer output must come from rendererOutput(splash.handshake), or the core asks for a screen that is already open")
		}
	}
	return findings
}

// checkWiring keeps the one launch path wired. launchUI is where the release,
// workspace, mode reset and renderer order lives; a caller that starts the
// renderer itself skips all of it, and no pinned test would notice because the
// tests drive launchUI directly.
func checkWiring(tr *tree) []string {
	src, ok := tr.files["internal/cmd/root.go"]
	if !ok {
		return []string{"internal/cmd/root.go: missing"}
	}
	fset := token.NewFileSet()
	file, err := parser.ParseFile(fset, "root.go", src, 0)
	if err != nil {
		return []string{"internal/cmd/root.go: cannot be parsed, so the launch wiring cannot be checked"}
	}

	var launches []*ast.CallExpr
	ast.Inspect(file, func(node ast.Node) bool {
		call, isCall := node.(*ast.CallExpr)
		if !isCall {
			return true
		}
		switch fn := call.Fun.(type) {
		case *ast.Ident:
			if fn.Name == "launchUI" {
				launches = append(launches, call)
			}
		case *ast.SelectorExpr:
			if fn.Sel.Name == "launchUI" {
				launches = append(launches, call)
			}
		}
		return true
	})
	if len(launches) != 1 {
		return []string{fmt.Sprintf("internal/cmd/root.go: the launch must go through launchUI exactly once (found %d); it owns the release -> workspace -> mode reset -> renderer order", len(launches))}
	}

	launch := launches[0]
	if len(launch.Args) == 0 {
		return []string{"internal/cmd/root.go: launchUI must take the renderer callback as its last argument"}
	}
	render, ok := launch.Args[len(launch.Args)-1].(*ast.FuncLit)
	if !ok {
		return []string{"internal/cmd/root.go: launchUI's last argument must be the function literal that starts the renderer"}
	}

	var early []int
	ast.Inspect(file, func(node ast.Node) bool {
		call, isCall := node.(*ast.CallExpr)
		if !isCall {
			return true
		}
		selector, isSelector := call.Fun.(*ast.SelectorExpr)
		if !isSelector || selector.Sel.Name != "Run" {
			return true
		}
		if receiver, isIdent := selector.X.(*ast.Ident); !isIdent || receiver.Name != "program" {
			return true
		}
		if call.Pos() < render.Pos() || call.End() > render.End() {
			early = append(early, fset.Position(call.Pos()).Line)
		}
		return true
	})
	if len(early) > 0 {
		return []string{fmt.Sprintf("internal/cmd/root.go:%d: the renderer must start inside launchUI's callback, after the release, the workspace and the mode reset", early[0])}
	}
	return nil
}

func checkGuards(tr *tree) []string {
	var findings []string
	for _, guard := range guardTests {
		src, ok := tr.files[guard.file]
		if !ok {
			findings = append(findings, fmt.Sprintf("%s: guard file is missing", guard.file))
			continue
		}
		text := string(src)

		// An ignored Rust test is not a guard. Go guards are checked through
		// their parsed bodies below, which also catches t.Skip.
		if strings.HasSuffix(guard.file, ".rs") && strings.Contains(text, "#[ignore]") {
			findings = append(findings, fmt.Sprintf("%s: a guard test is #[ignore]d; an ignored test is not a guard", guard.file))
		}

		lines := strings.Split(text, "\n")
		for _, want := range guard.contains {
			// The signature must start a line, so a comment that mentions
			// it cannot stand in for the test itself.
			found := false
			for _, line := range lines {
				if strings.HasPrefix(strings.TrimSpace(line), want) {
					found = true
					break
				}
			}
			if !found {
				findings = append(findings, fmt.Sprintf("%s: the contract guard `%s` is gone; do not delete, rename or skip it", guard.file, want))
				continue
			}

			if strings.HasSuffix(guard.file, ".go") {
				skipped, asserted, ok := inspectGoGuard(src, want)
				if !ok {
					findings = append(findings, fmt.Sprintf("%s: the body of `%s` cannot be parsed; keep it a plain test function", guard.file, want))
					continue
				}
				if skipped {
					findings = append(findings, fmt.Sprintf("%s: `%s` is skipped; a skipped test is not a guard", guard.file, want))
				}
				if !asserted {
					findings = append(findings, fmt.Sprintf("%s: `%s` has no assertions; it no longer guards anything", guard.file, want))
				}
				continue
			}

			body, ok := rustGuardBody(text, want)
			if !ok {
				findings = append(findings, fmt.Sprintf("%s: the body of `%s` cannot be read; keep it a plain function", guard.file, want))
				continue
			}
			if !strings.Contains(body, "assert!") && !strings.Contains(body, "assert_eq!") && !strings.Contains(body, "assert_ne!") {
				findings = append(findings, fmt.Sprintf("%s: `%s` has no assertions; it no longer guards anything", guard.file, want))
			}
		}
	}
	return findings
}

// inspectGoGuard parses a guard test and reports whether it is skipped and
// whether it still asserts anything. Parsing the body keeps a raw string that
// contains a brace from ending the test early, and it notices a body that only
// mentions `require` without asserting.
func inspectGoGuard(src []byte, signature string) (skipped, asserted, ok bool) {
	name := strings.TrimSuffix(strings.TrimPrefix(signature, "func "), "(")
	file, err := parser.ParseFile(token.NewFileSet(), "guard_test.go", src, 0)
	if err != nil {
		return false, false, false
	}
	for _, declaration := range file.Decls {
		fn, isFunc := declaration.(*ast.FuncDecl)
		if !isFunc || fn.Name.Name != name || fn.Body == nil {
			continue
		}
		ast.Inspect(fn.Body, func(node ast.Node) bool {
			call, isCall := node.(*ast.CallExpr)
			if !isCall {
				return true
			}
			selector, isSelector := call.Fun.(*ast.SelectorExpr)
			if !isSelector {
				return true
			}
			receiver, isIdent := selector.X.(*ast.Ident)
			if !isIdent {
				return true
			}
			switch receiver.Name {
			case "t":
				switch selector.Sel.Name {
				case "Skip", "SkipNow", "Skipf":
					skipped = true
				case "Fatal", "Fatalf", "Error", "Errorf", "Fail", "FailNow":
					asserted = true
				}
			case "require", "assert":
				if selector.Sel.Name != "New" {
					asserted = true
				}
			}
			return true
		})
		return skipped, asserted, true
	}
	return false, false, false
}

// rustGuardBody returns a Rust guard test's body, so an emptied-out test
// cannot pass for the test it replaced.
func rustGuardBody(src, signature string) (string, bool) {
	name := strings.TrimSuffix(strings.TrimPrefix(signature, "fn "), "(")
	start, end, ok := rustFunctionBody([]byte(src), name)
	if !ok {
		return "", false
	}
	return src[start:end], true
}

func loadTree(root string) (*tree, error) {
	tr := &tree{files: make(map[string][]byte)}
	for _, dir := range []string{"internal", filepath.Join("launcher", "src"), "tools"} {
		base := filepath.Join(root, dir)
		err := filepath.WalkDir(base, func(file string, entry fs.DirEntry, err error) error {
			if err != nil {
				return err
			}
			if entry.IsDir() {
				return nil
			}
			name := entry.Name()
			if !strings.HasSuffix(name, ".go") && !strings.HasSuffix(name, ".rs") {
				return nil
			}
			rel, err := filepath.Rel(root, file)
			if err != nil {
				return err
			}
			data, err := os.ReadFile(file)
			if err != nil {
				return err
			}
			tr.files[filepath.ToSlash(rel)] = data
			return nil
		})
		if err != nil {
			return nil, fmt.Errorf("read %s: %w", base, err)
		}
	}
	if data, err := os.ReadFile(filepath.Join(root, ManifestRel)); err == nil {
		tr.files[ManifestRel] = data
	} else if !errors.Is(err, fs.ErrNotExist) {
		return nil, fmt.Errorf("read %s: %w", ManifestRel, err)
	}
	return tr, nil
}

func sortedFiles(tr *tree) []string {
	files := make([]string, 0, len(tr.files))
	for file := range tr.files {
		files = append(files, file)
	}
	sort.Strings(files)
	return files
}

// contentHash normalizes line endings first: the contract must not depend on
// the checkout's core.autocrlf.
func contentHash(data []byte) string {
	normalized := bytes.ReplaceAll(data, []byte("\r\n"), []byte("\n"))
	sum := sha256.Sum256(normalized)
	return hex.EncodeToString(sum[:])
}

func lineOf(text string, index int) int {
	if index < 0 {
		return 0
	}
	return strings.Count(text[:index], "\n") + 1
}

func inAnySpan(spans [][2]int, at int) bool {
	for _, span := range spans {
		if at >= span[0] && at < span[1] {
			return true
		}
	}
	return false
}

// goStringConst reads a `const NAME = "..." + "..."` declaration. The handoff
// must stay a plain concatenation of literals so the check can read it
// without running the core.
func goStringConst(src []byte, name string) (string, error) {
	text := string(src)
	marker := "const " + name + " ="
	start := strings.Index(text, marker)
	if start < 0 {
		return "", fmt.Errorf("is not declared as `const %s =`", name)
	}

	var declaration strings.Builder
	for _, line := range strings.Split(text[start+len(marker):], "\n") {
		if strings.TrimSpace(line) == "" {
			break
		}
		if strings.HasPrefix(line, "const ") || strings.HasPrefix(line, "var ") ||
			strings.HasPrefix(line, "func ") || strings.HasPrefix(line, "type ") {
			break
		}
		declaration.WriteString(line)
		declaration.WriteByte('\n')
	}

	rest := declaration.String()
	var value strings.Builder
	for {
		open := strings.IndexByte(rest, '"')
		if open < 0 {
			break
		}
		closing := open + 1
		for closing < len(rest) {
			if rest[closing] == '\\' {
				closing += 2
				continue
			}
			if rest[closing] == '"' {
				break
			}
			closing++
		}
		if closing >= len(rest) {
			return "", fmt.Errorf("has an unterminated string literal")
		}
		part, err := strconv.Unquote(rest[open : closing+1])
		if err != nil {
			return "", fmt.Errorf("has a bad string literal: %w", err)
		}
		value.WriteString(part)
		rest = rest[closing+1:]
	}
	if value.Len() == 0 {
		return "", fmt.Errorf("has no string value")
	}
	return value.String(), nil
}

// rustByteConst reads a `pub const NAME: &[u8] = b"..."` declaration,
// including the backslash-newline continuations the launcher uses to keep the
// literals readable.
func rustByteConst(src []byte, name string) (string, error) {
	text := string(src)
	marker := "pub const " + name + ": &[u8]"
	start := strings.Index(text, marker)
	if start < 0 {
		return "", fmt.Errorf("is not declared as `pub const %s: &[u8] = b\"...\"`", name)
	}
	body := text[start+len(marker):]

	// The literal may sit on the next line, as ENTER does after a rustfmt
	// line break, but it must belong to this declaration.
	quote := strings.Index(body, `b"`)
	semicolon := strings.IndexByte(body, ';')
	if quote < 0 || (semicolon >= 0 && quote > semicolon) {
		return "", fmt.Errorf("is not declared as a byte string literal")
	}
	body = body[quote+2:]

	var value []byte
	for i := 0; i < len(body); i++ {
		c := body[i]
		if c == '"' {
			return string(value), nil
		}
		if c != '\\' {
			value = append(value, c)
			continue
		}

		i++
		if i >= len(body) {
			return "", fmt.Errorf("has a trailing backslash")
		}
		switch body[i] {
		case 'x':
			if i+2 >= len(body) {
				return "", fmt.Errorf("has a truncated hex escape")
			}
			decoded, err := strconv.ParseUint(body[i+1:i+3], 16, 8)
			if err != nil {
				return "", fmt.Errorf("has a bad hex escape: %w", err)
			}
			value = append(value, byte(decoded))
			i += 2
		case 'n':
			value = append(value, '\n')
		case 'r':
			value = append(value, '\r')
		case 't':
			value = append(value, '\t')
		case '0':
			value = append(value, 0)
		case '\\':
			value = append(value, '\\')
		case '"':
			value = append(value, '"')
		case '\n', '\r':
			// A line continuation drops the newline and the indentation
			// that follows it.
			for i+1 < len(body) && (body[i+1] == ' ' || body[i+1] == '\t' ||
				body[i+1] == '\n' || body[i+1] == '\r') {
				i++
			}
		default:
			return "", fmt.Errorf("has an unsupported escape \\%c", body[i])
		}
	}
	return "", fmt.Errorf("has an unterminated byte string")
}

// rustFunctionBody returns the byte span of an `fn name(...) { ... }` body.
func rustFunctionBody(src []byte, name string) (int, int, bool) {
	text := string(src)
	start := strings.Index(text, "fn "+name+"(")
	if start < 0 {
		return 0, 0, false
	}
	open := strings.IndexByte(text[start:], '{')
	if open < 0 {
		return 0, 0, false
	}
	end, ok := rustBlockEnd(text, start+open)
	if !ok {
		return 0, 0, false
	}
	return start, end, true
}

// rustBlockEnd returns the end of the block that opens at open.
func rustBlockEnd(text string, open int) (int, bool) {
	depth := 0
	for i := open; i < len(text); i++ {
		switch text[i] {
		case '{':
			depth++
		case '}':
			depth--
			if depth == 0 {
				return i + 1, true
			}
		}
	}
	return 0, false
}
