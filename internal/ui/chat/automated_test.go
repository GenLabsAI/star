package chat

import (
	"strings"
	"testing"

	"charm.land/lipgloss/v2"
	"github.com/charmbracelet/crush/internal/message"
	"github.com/charmbracelet/crush/internal/ui/styles"
	"github.com/charmbracelet/x/ansi"
	"github.com/stretchr/testify/require"
)

const (
	wakeupPrompt = "Wakeup: the release build finished. Check the CI result and report back."
	yeehawPrompt = "Stop reading. Add debug logs to the entry point and run the server to trace the execution path."
)

// newAutomatedItem builds a user-role item, optionally marked automated.
func newAutomatedItem(t *testing.T, text string, automated bool) *UserMessageItem {
	t.Helper()
	sty := styles.CharmtonePantera()
	msg := &message.Message{
		ID:   "user-automated",
		Role: message.User,
		Parts: []message.ContentPart{message.TextContent{
			Text:      text,
			Automated: automated,
		}},
	}
	item, ok := NewUserMessageItem(&sty, msg, nil).(*UserMessageItem)
	require.True(t, ok, "NewUserMessageItem must return *UserMessageItem")
	return item
}

// styleOpen returns the SGR sequence a style writes before its text.
func styleOpen(s lipgloss.Style) string {
	rendered := s.Render("x")
	return rendered[:strings.Index(rendered, "x")]
}

// badgeLine returns the first rendered line, plain, without the block's left
// bar, as the reader sees it.
func badgeLine(rendered string) string {
	first, _, _ := strings.Cut(rendered, "\n")
	return strings.TrimSpace(strings.TrimLeft(ansi.Strip(first), "│▌ "))
}

// TestWakeupPromptDrawsAsAutomated is the scheduled-wakeup case: the block
// must carry the badge and the muted body colour, not the typed one.
func TestWakeupPromptDrawsAsAutomated(t *testing.T) {
	t.Parallel()

	item := newAutomatedItem(t, wakeupPrompt, true)
	out := item.Render(80)

	require.Equal(t, AutomatedBadgeLabel, badgeLine(out),
		"an automated block starts with the badge on its top right")
	require.Contains(t, ansi.Strip(out), "the release build finished",
		"the automated text keeps its wording")
	require.Contains(t, out, styleOpen(item.sty.Messages.AutomatedText),
		"the body draws in the muted automated colour")
	require.NotContains(t, out, styleOpen(item.sty.Messages.UserFocused),
		"the automated block must not use the typed-message colour")
}

// TestYeehawPromptDrawsAsAutomated is the yeehaw case: the generated prompt
// goes through the same marked path, so it draws as automated too.
func TestYeehawPromptDrawsAsAutomated(t *testing.T) {
	t.Parallel()

	item := newAutomatedItem(t, yeehawPrompt, true)
	out := item.Render(80)

	require.Equal(t, AutomatedBadgeLabel, badgeLine(out))
	require.Contains(t, ansi.Strip(out), "the execution path",
		"the yeehaw text keeps its wording")
	require.Contains(t, out, styleOpen(item.sty.Messages.AutomatedBlurred),
		"the automated block uses the muted bar")
	require.Contains(t, out, styleOpen(item.sty.Messages.AutomatedText))
}

// TestTypedPromptStaysANormalMessage pins the other direction: an unmarked
// prompt must look exactly like it does today.
func TestTypedPromptStaysANormalMessage(t *testing.T) {
	t.Parallel()

	const typed = "Refactor the auth module"
	item := newAutomatedItem(t, typed, false)
	out := item.Render(80)

	require.NotContains(t, ansi.Strip(out), AutomatedBadgeLabel,
		"a typed message carries no badge")
	require.Contains(t, ansi.Strip(out), typed)
	require.Contains(t, out, styleOpen(item.sty.Messages.UserBlurred),
		"a typed message keeps its normal bar")
	require.NotContains(t, out, styleOpen(item.sty.Messages.AutomatedText),
		"a typed message keeps its normal text colour")
}

// TestAutomatedBadgeFitsNarrowTerminal checks the badge at 80 columns and
// below: it must not push the text off the block or wrap it badly.
func TestAutomatedBadgeFitsNarrowTerminal(t *testing.T) {
	t.Parallel()

	for _, width := range []int{80, 40, 12} {
		item := newAutomatedItem(t, wakeupPrompt, true)
		out := item.Render(width)
		for _, line := range strings.Split(out, "\n") {
			require.LessOrEqual(t, ansi.StringWidth(line), width,
				"no line may exceed the terminal width at %d columns", width)
		}
		plain := ansi.Strip(out)
		require.Contains(t, plain, "Wakeup:", "the prompt text survives at %d columns", width)
		if width >= len(AutomatedBadgeLabel)+2 {
			require.Contains(t, plain, AutomatedBadgeLabel,
				"the badge shows in full at %d columns", width)
		}
	}
}
