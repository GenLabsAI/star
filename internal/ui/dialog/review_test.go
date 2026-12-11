package dialog

import (
	"testing"

	tea "charm.land/bubbletea/v2"
	"github.com/charmbracelet/crush/internal/review"
	"github.com/charmbracelet/crush/internal/ui/common"
	"github.com/stretchr/testify/require"
)

func newReviewPane(t *testing.T) *Review {
	t.Helper()
	return NewReview(common.DefaultCommon(nil), review.Changes)
}

func liveFindings() string {
	return "REVIEW_FINDING {\"severity\":\"major\",\"title\":\"Changed limit breaks caller\",\"file\":\"limits.go\",\"line\":12}\n" +
		"REVIEW_FINDING {\"severity\":\"minor\",\"title\":\"Swallowed close error\",\"file\":\"store.go\",\"line\":44}\n"
}

func TestReviewPaneFillsLiveAndFinishes(t *testing.T) {
	t.Parallel()
	pane := newReviewPane(t)
	require.True(t, pane.Running())

	added := pane.AddText(liveFindings())
	require.Len(t, added, 2)
	require.True(t, pane.Running(), "findings alone do not end the review")

	require.Empty(t, pane.AddText(liveFindings()), "a repeated update adds nothing")

	pane.SetDone()
	require.False(t, pane.Running())
	require.True(t, pane.Finished())
	require.Len(t, pane.Findings(), 2)
}

func TestReviewPaneMultiSelectWithKeys(t *testing.T) {
	t.Parallel()
	pane := newReviewPane(t)
	pane.AddText(liveFindings())
	pane.SetDone()

	// Move to the second finding and check it.
	require.Nil(t, pane.HandleMsg(tea.KeyPressMsg{Code: tea.KeyDown}))
	require.Nil(t, pane.HandleMsg(tea.KeyPressMsg{Code: tea.KeySpace, Text: " "}))
	require.Len(t, pane.Selected(), 1)
	require.Equal(t, "Swallowed close error", pane.Selected()[0].Title)

	// Enter carries exactly the checked finding.
	action := pane.HandleMsg(tea.KeyPressMsg{Code: tea.KeyEnter})
	fix, ok := action.(ActionReviewFix)
	require.True(t, ok)
	require.False(t, fix.All)
	require.Len(t, fix.Findings, 1)
	require.Equal(t, "Swallowed close error", fix.Findings[0].Title)

	// Fix All carries every finding, not just the checked one.
	action = pane.HandleMsg(tea.KeyPressMsg{Code: 'a', Text: "A", Mod: tea.ModShift})
	fix, ok = action.(ActionReviewFix)
	require.True(t, ok)
	require.True(t, fix.All)
	require.Len(t, fix.Findings, 2)
}

func TestReviewPaneIgnoresSelectionWhileRunning(t *testing.T) {
	t.Parallel()
	pane := newReviewPane(t)
	pane.AddText(liveFindings())
	require.Nil(t, pane.HandleMsg(tea.KeyPressMsg{Code: tea.KeySpace, Text: " "}))
	require.Empty(t, pane.Selected())
	require.True(t, pane.Running())
}
