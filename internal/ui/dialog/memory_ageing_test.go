package dialog

import (
	"testing"
	"time"

	"charm.land/bubbles/v2/help"
	"github.com/charmbracelet/crush/internal/memory"
	"github.com/charmbracelet/crush/internal/ui/common"
	"github.com/charmbracelet/crush/internal/ui/styles"
	"github.com/stretchr/testify/require"
)

func memoryItemForTest(name string, state memory.AgeState, idle time.Duration, reads int) memory.Item {
	return memory.Item{
		Name:        name,
		Scope:       memory.ScopeRepo,
		Summary:     "Something the agent learned.",
		Updated:     time.Now().Add(-idle),
		Reads:       reads,
		LastUsed:    time.Now().Add(-idle),
		State:       state,
		Idle:        idle,
		FadeAfter:   30 * 24 * time.Hour,
		RetireAfter: 90 * 24 * time.Hour,
	}
}

// TestMemoryDialogShowsAgeing is the visual half of the ageing contract:
// the dialog, not a log, is where a user sees why a note is fading.
func TestMemoryDialogShowsAgeing(t *testing.T) {
	t.Parallel()

	s := styles.CharmtonePantera()
	m := &Memory{com: &common.Common{Styles: &s}, width: 90}
	m.help = help.New()
	m.help.Styles = s.DialogHelpStyles()
	m.items = []memory.Item{
		memoryItemForTest("go-test-count-flag", memory.AgeActive, 2*24*time.Hour, 2),
		memoryItemForTest("old-idea", memory.AgeFading, 41*24*time.Hour, 0),
		memoryItemForTest("dead-note", memory.AgeRetired, 120*24*time.Hour, 0),
	}

	list := m.innerContent(70)
	require.Contains(t, list, "2 reads, 2 days ago", "a used note shows its reads")
	require.Contains(t, list, "fading, 41 days idle", "the list says a note is fading")
	require.Contains(t, list, "retired, 120 days idle", "the list says a note is retired")

	// Open the retired note: the reason is in the dialog, not only in the
	// list label.
	m.cursor = 2
	m.detail = true
	m.body = []string{"The build box has no C compiler."}
	detail := m.dialogContent()
	require.Contains(t, detail, "Retired: unused for 120 days and never read")
	require.Contains(t, detail, "memory search still finds it")
	require.Contains(t, detail, "The build box has no C compiler.", "the note itself is still readable")
}
