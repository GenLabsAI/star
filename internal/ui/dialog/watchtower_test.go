package dialog

import (
	"encoding/json"
	"image"
	"io"
	"net/http"
	"net/http/httptest"
	"sync"
	"testing"
	"time"

	tea "charm.land/bubbletea/v2"
	"github.com/charmbracelet/crush/internal/cloud"
	"github.com/charmbracelet/crush/internal/question"
	"github.com/charmbracelet/crush/internal/ui/common"
	"github.com/charmbracelet/crush/internal/ui/styles"
	"github.com/charmbracelet/crush/internal/watchtower"
	"github.com/charmbracelet/crush/internal/workspace"
	uv "github.com/charmbracelet/ultraviolet"
	"github.com/charmbracelet/x/ansi"
	"github.com/stretchr/testify/require"
)

func newWatchtowerForTest() *Watchtower {
	s := styles.CharmtonePantera()
	com := &common.Common{Styles: &s}
	return newWatchtower(com, watchtower.New(nil, nil, "here", "", ""))
}

type watchtowerAnswerCall struct {
	batchID   string
	responses []question.Answer
}

type watchtowerAnswerWorkspace struct {
	workspace.Workspace
	mu    sync.Mutex
	calls []watchtowerAnswerCall
	ok    bool
}

func (w *watchtowerAnswerWorkspace) QuestionAnswer(batchID string, responses []question.Answer) bool {
	w.mu.Lock()
	defer w.mu.Unlock()
	w.calls = append(w.calls, watchtowerAnswerCall{batchID: batchID, responses: responses})
	return w.ok
}

func newWatchtowerWithWorkspace(ws workspace.Workspace) *Watchtower {
	s := styles.CharmtonePantera()
	com := &common.Common{Styles: &s, Workspace: ws}
	return newWatchtower(com, watchtower.New(nil, nil, "here", "", ""))
}

func drawWatchtower(w *Watchtower, width, height int) string {
	scr := uv.NewScreenBuffer(width, height)
	w.Draw(scr, image.Rect(0, 0, width, height))
	return ansi.Strip(scr.Render())
}

func localWaitingQuestion() *question.Request {
	return &question.Request{
		ID:        "batch-1",
		SessionID: "local-wait",
		Questions: []question.Question{{
			ID:          "q1",
			Type:        question.TypeYesNo,
			Text:        "Approve the release upload?",
			Description: "The bundle is built and ready to upload.",
		}},
	}
}

func watchtowerTestSnapshot() watchtower.Snapshot {
	now := time.Now()
	return watchtower.Snapshot{
		SignedIn: true,
		Machine:  "here",
		At:       now,
		Sessions: []watchtower.Session{
			{
				ID: "local-run", LocalSessionID: "local-run", Title: "Running local agent",
				Project: "github.com/genlabsai/star", Source: "local", Machine: "here", Model: "deca-2.6-mini",
				State: watchtower.StateRunning, RunID: "run-1", StartedAt: now.Add(-time.Minute),
				Recent: []watchtower.Event{{At: now, Role: "assistant", Text: "Reading files"}},
			},
			{
				ID: "local-done", LocalSessionID: "local-done", Title: "Finished local agent",
				Project: "github.com/genlabsai/star", Source: "local", Machine: "here", Model: "deca-2.6-mini",
				State: watchtower.StateDone, RunID: "run-2",
				StartedAt: now.Add(-time.Hour), EndedAt: now.Add(-time.Minute), LastActivity: now.Add(-time.Minute),
				Recent: []watchtower.Event{{At: now.Add(-time.Minute), Role: "assistant", Text: "All tests pass."}},
			},
			{
				ID: "cloud-done", ThreadID: "thread-cloud", Title: "Finished cloud agent",
				Source: "cloud", Machine: "deca cloud", Model: "deca-2.5-mini",
				State: watchtower.StateDone, RunID: "run-3",
				StartedAt: now.Add(-time.Hour), EndedAt: now.Add(-5 * time.Minute), LastActivity: now.Add(-5 * time.Minute),
				Recent: []watchtower.Event{
					{At: now.Add(-5 * time.Minute), Role: "assistant", Text: "Bundle built."},
					{At: now.Add(-6 * time.Minute), Role: "user", Text: "Build the bundle."},
				},
			},
			{
				ID: "cloud-wait", ThreadID: "thread-wait", Title: "Waiting cloud agent",
				Source: "cloud", Machine: "deca cloud", Model: "deca-2.5-mini",
				State: watchtower.StateWaiting, RunID: "run-4", StartedAt: now.Add(-2 * time.Minute),
				Recent: []watchtower.Event{{At: now.Add(-time.Minute), Role: "assistant", Text: "Need approval."}},
			},
			{
				ID: "local-wait", LocalSessionID: "local-wait", Title: "Waiting local agent",
				Project: "github.com/genlabsai/star", Source: "local", Machine: "here", Model: "deca-2.6-mini",
				State: watchtower.StateWaiting, RunID: "run-5", StartedAt: now.Add(-2 * time.Minute),
				Question: localWaitingQuestion(),
				Recent:   []watchtower.Event{{At: now.Add(-time.Minute), Role: "assistant", Text: "The upload needs a yes or no."}},
			},
			{
				ID: "cloud-fail", ThreadID: "thread-fail", Title: "Failed cloud agent",
				Source: "cloud", Machine: "deca cloud", Model: "deca-2.5-pro", State: watchtower.StateFailed, RunID: "run-6",
				StartedAt: now.Add(-time.Hour), EndedAt: now.Add(-10 * time.Minute), LastActivity: now.Add(-10 * time.Minute),
				Recent: []watchtower.Event{{At: now.Add(-10 * time.Minute), Role: "assistant", Text: "Permission denied."}},
			},
		},
	}
}

func selectWatchtowerTitle(t *testing.T, w *Watchtower, width, height int, title string) {
	t.Helper()
	drawWatchtower(w, width, height)
	for i, row := range w.Sessions() {
		if row.Title != title {
			continue
		}
		w.selectCard(i)
		w.needReveal = true
		drawWatchtower(w, width, height)
		return
	}
	t.Fatalf("no watchtower card titled %q", title)
}

func findCard(t *testing.T, layout canvasLayout, index int) canvasCard {
	t.Helper()
	c, ok := layout.card(index)
	require.True(t, ok, "card %d must be laid out", index)
	return c
}

func cardsIntersect(a, b canvasCard) bool {
	return a.x < b.x+b.w && b.x < a.x+a.w && a.y < b.y+b.h && b.y < a.y+a.h
}

func TestWatchtowerScreenIsFullAndOrganised(t *testing.T) {
	t.Parallel()
	w := newWatchtowerForTest()
	w.SetSnapshot(watchtowerTestSnapshot())
	view := drawWatchtower(w, 140, 45)
	require.Contains(t, view, "Watchtower")
	require.Contains(t, view, "live")
	require.Contains(t, view, "RUNNING")
	require.Contains(t, view, "WAITING ON YOU")
	require.Contains(t, view, "DONE")
	require.Contains(t, view, "FAILED")
	require.Contains(t, view, "Running local agent")
	require.Contains(t, view, "this machine")
	require.Contains(t, view, "cloud")
	require.Contains(t, view, "deca-2.6-mini")
	require.Contains(t, view, "Reading files")
	require.Contains(t, view, "All tests pass.")
	require.Contains(t, view, "enter to type your answer")
	require.Contains(t, view, "enter to open in chat")
	require.NotContains(t, view, "can't answer from here")
}

// TestWatchtowerCanvasScattersCardsAndSizesByState checks the calm scatter:
// no overlaps, different state sizes, and running cards out at the edges.
func TestWatchtowerCanvasScattersCardsAndSizesByState(t *testing.T) {
	t.Parallel()
	w := newWatchtowerForTest()
	w.SetSnapshot(watchtowerTestSnapshot())
	drawWatchtower(w, 140, 45)
	layout := w.lastLayout
	require.Len(t, layout.cards, len(w.Sessions()))

	for i := 0; i < len(layout.cards); i++ {
		for j := i + 1; j < len(layout.cards); j++ {
			require.False(t, cardsIntersect(layout.cards[i], layout.cards[j]),
				"cards %d and %d must not overlap", i, j)
		}
	}

	waiting := findCard(t, layout, sliceIndex(w.Sessions(), "local-wait"))
	done := findCard(t, layout, sliceIndex(w.Sessions(), "local-done"))
	running := findCard(t, layout, sliceIndex(w.Sessions(), "local-run"))
	require.Equal(t, cardKindBig, waiting.kind)
	require.Equal(t, cardKindSmall, done.kind)
	require.Equal(t, cardKindTiny, running.kind)
	require.Greater(t, waiting.w, done.w, "waiting cards are bigger than done cards")
	require.Greater(t, waiting.h, done.h, "waiting cards are taller than done cards")
	require.Greater(t, done.w, running.w, "running cards are smaller than done cards")
	require.Greater(t, done.h, running.h, "running cards are shorter than done cards")

	// Scattered, not a strict grid: cards do not all share x or y.
	xs, ys := map[int]bool{}, map[int]bool{}
	for _, c := range layout.cards {
		xs[c.x] = true
		ys[c.y] = true
	}
	require.GreaterOrEqual(t, len(xs), 3, "cards should be scattered across columns")
	require.GreaterOrEqual(t, len(ys), 3, "cards should be scattered down the board")

	// Running cards sit out toward the edges, away from the waiting centre.
	waitingEdge := min(waiting.x, layout.width-(waiting.x+waiting.w))
	runningEdge := min(running.x, layout.width-(running.x+running.w))
	require.Less(t, runningEdge, waitingEdge, "running card should sit farther out than the waiting card")

	// The five-card board fits on one screen at 140 columns.
	require.Equal(t, 140-2, layout.width, "a small board fits the viewport width")
	require.Equal(t, 45-len(w.topLines(140))-1, layout.height, "a small board fits the viewport height")
}

func sliceIndex(rows []watchtower.Session, id string) int {
	for i, row := range rows {
		if row.ID == id {
			return i
		}
	}
	return -1
}

func TestWatchtowerNavigationMovesBetweenCards(t *testing.T) {
	t.Parallel()
	w := newWatchtowerForTest()
	w.SetSnapshot(watchtowerTestSnapshot())
	drawWatchtower(w, 140, 45)
	layout := w.lastLayout

	// Start on the waiting card and move in a direction that has a card.
	w.selectCard(sliceIndex(w.Sessions(), "local-wait"))
	cur := findCard(t, layout, w.selected)
	dirs := []struct {
		name string
		msg  tea.KeyPressMsg
	}{
		{"left", tea.KeyPressMsg{Code: tea.KeyLeft}},
		{"right", tea.KeyPressMsg{Code: tea.KeyRight}},
		{"up", tea.KeyPressMsg{Code: tea.KeyUp}},
		{"down", tea.KeyPressMsg{Code: tea.KeyDown}},
	}
	moved := false
	for _, d := range dirs {
		w.selected = cur.index
		w.selectedID = w.Sessions()[cur.index].ID
		before := w.selected
		w.HandleMsg(d.msg)
		if w.selected == before {
			continue
		}
		next := findCard(t, layout, w.selected)
		dx := next.x*2 + next.w - (cur.x*2 + cur.w)
		dy := next.y*2 + next.h - (cur.y*2 + cur.h)
		switch d.name {
		case "left":
			require.Less(t, dx, 0)
		case "right":
			require.Greater(t, dx, 0)
		case "up":
			require.Less(t, dy, 0)
		case "down":
			require.Greater(t, dy, 0)
		}
		moved = true
		break
	}
	require.True(t, moved, "at least one direction moves to another card")
}

func TestWatchtowerOpenLocalAndRemoteAndMarkSeen(t *testing.T) {
	t.Parallel()
	w := newWatchtowerForTest()
	w.SetSnapshot(watchtowerTestSnapshot())
	countBefore := len(w.Sessions())

	// Enter on a finished local card opens its session and removes it.
	selectWatchtowerTitle(t, w, 140, 45, "Finished local agent")
	action := w.HandleMsg(tea.KeyPressMsg{Code: tea.KeyEnter})
	selectAction, ok := action.(ActionSelectSession)
	require.True(t, ok, "enter on a local agent opens its session")
	require.Equal(t, "local-done", selectAction.Session.ID)
	require.Len(t, w.Sessions(), countBefore-1, "a finished card leaves the screen once opened")

	// A running agent stays on the screen after it is opened.
	selectWatchtowerTitle(t, w, 140, 45, "Running local agent")
	action = w.HandleMsg(tea.KeyPressMsg{Code: tea.KeyEnter})
	selectAction, ok = action.(ActionSelectSession)
	require.True(t, ok)
	require.Equal(t, "local-run", selectAction.Session.ID)
	require.Len(t, w.Sessions(), countBefore-1)
}

func TestWatchtowerOpensCloudCardInNormalChatAndMarksSeen(t *testing.T) {
	t.Parallel()
	w := newWatchtowerForTest()
	w.SetSnapshot(watchtowerTestSnapshot())
	drawWatchtower(w, 100, 30)

	selectWatchtowerTitle(t, w, 100, 30, "Finished cloud agent")
	action := w.HandleMsg(tea.KeyPressMsg{Code: tea.KeyEnter})
	openAction, ok := action.(ActionOpenCloudThread)
	require.True(t, ok, "a cloud card opens the normal chat view in cloud mode")
	require.Equal(t, "thread-cloud", openAction.ThreadID)
	require.Equal(t, "Finished cloud agent", openAction.Title)

	// The dashboard keeps the card list; the opened finished card is gone.
	grid := drawWatchtower(w, 100, 30)
	require.NotContains(t, grid, "Finished cloud agent")
	require.Contains(t, grid, "Waiting cloud agent")
}

func TestWatchtowerRemoteWaitingOpensNormalChat(t *testing.T) {
	t.Parallel()
	w := newWatchtowerForTest()
	w.SetSnapshot(watchtowerTestSnapshot())
	view := drawWatchtower(w, 140, 45)
	require.Contains(t, view, "enter to open in chat")

	selectWatchtowerTitle(t, w, 140, 45, "Waiting cloud agent")
	action := w.HandleMsg(tea.KeyPressMsg{Code: tea.KeyEnter})
	openAction, ok := action.(ActionOpenCloudThread)
	require.True(t, ok, "a waiting cloud card opens the normal chat view")
	require.Equal(t, "thread-wait", openAction.ThreadID)
}

func TestWatchtowerExpandedWaitingCardShovesOthersAside(t *testing.T) {
	t.Parallel()
	w := newWatchtowerForTest()
	w.SetSnapshot(watchtowerTestSnapshot())
	drawWatchtower(w, 140, 45)

	waitIdx := sliceIndex(w.Sessions(), "local-wait")
	selectWatchtowerTitle(t, w, 140, 45, "Waiting local agent")
	before := w.lastLayout
	beforeWaiting := findCard(t, before, waitIdx)

	w.HandleMsg(tea.KeyPressMsg{Code: tea.KeyEnter})
	require.Equal(t, waitIdx, w.expanded, "enter expands the waiting card in place")
	require.NotNil(t, w.form)

	view := drawWatchtower(w, 140, 45)
	after := w.lastLayout
	expanded := findCard(t, after, waitIdx)
	require.Equal(t, cardKindExpanded, expanded.kind)
	require.Greater(t, expanded.w, beforeWaiting.w, "the expanded card is bigger")
	require.GreaterOrEqual(t, expanded.h, beforeWaiting.h, "the expanded card is taller")

	require.Contains(t, view, "Approve the release upload?")
	require.Contains(t, view, "Yes")
	require.Contains(t, view, "No")
	require.Contains(t, view, "esc closes the card")

	// The open card is fully on screen.
	innerW, bodyH := w.bodyDims()
	require.GreaterOrEqual(t, expanded.x-w.camX, 0)
	require.LessOrEqual(t, expanded.x-w.camX+expanded.w, innerW)
	require.GreaterOrEqual(t, expanded.y-w.camY, 0)
	require.LessOrEqual(t, expanded.y-w.camY+expanded.h, bodyH)

	// Every card still clears every other card.
	for i := 0; i < len(after.cards); i++ {
		for j := i + 1; j < len(after.cards); j++ {
			require.False(t, cardsIntersect(after.cards[i], after.cards[j]),
				"cards %d and %d must not overlap after expanding", i, j)
		}
	}
	// Other cards were pushed aside to make room for the open card.
	shifted := 0
	for _, c := range after.cards {
		if c.index == waitIdx {
			continue
		}
		old := findCard(t, before, c.index)
		if old.x != c.x || old.y != c.y {
			shifted++
		}
	}
	require.Greater(t, shifted, 0, "other cards should re-flow around the expanded card")
}

func TestWatchtowerAnswerFromExpandedCard(t *testing.T) {
	t.Parallel()
	ws := &watchtowerAnswerWorkspace{ok: true}
	w := newWatchtowerWithWorkspace(ws)
	w.SetSnapshot(watchtowerTestSnapshot())
	selectWatchtowerTitle(t, w, 140, 45, "Waiting local agent")

	w.HandleMsg(tea.KeyPressMsg{Code: tea.KeyEnter})
	require.NotNil(t, w.form)

	// Yes to the yes/no question submits the form.
	w.HandleMsg(tea.KeyPressMsg{Code: tea.KeyLeft})
	w.HandleMsg(tea.KeyPressMsg{Code: tea.KeyEnter})

	require.Len(t, ws.calls, 1, "the answer must go through the workspace question route")
	require.Equal(t, "batch-1", ws.calls[0].batchID)
	require.Len(t, ws.calls[0].responses, 1)
	require.NotNil(t, ws.calls[0].responses[0].Yes)
	require.True(t, *ws.calls[0].responses[0].Yes)

	require.Equal(t, -1, w.expanded, "the card collapses after the answer is sent")
	require.Nil(t, w.form)
	require.Contains(t, w.notice, "Answer sent")

	view := drawWatchtower(w, 140, 45)
	require.Contains(t, view, "Answer sent")
	require.NotContains(t, view, "Approve the release upload?")
	for _, row := range w.Sessions() {
		if row.ID == "local-wait" {
			require.Nil(t, row.Question)
			require.NotEqual(t, watchtower.StateWaiting, row.State)
		}
	}
}

func TestWatchtowerAnswerNotFakedWhenWorkspaceRefuses(t *testing.T) {
	t.Parallel()
	ws := &watchtowerAnswerWorkspace{ok: false}
	w := newWatchtowerWithWorkspace(ws)
	w.SetSnapshot(watchtowerTestSnapshot())
	selectWatchtowerTitle(t, w, 140, 45, "Waiting local agent")

	w.HandleMsg(tea.KeyPressMsg{Code: tea.KeyEnter})
	require.NotNil(t, w.form)
	w.HandleMsg(tea.KeyPressMsg{Code: tea.KeyLeft})
	w.HandleMsg(tea.KeyPressMsg{Code: tea.KeyEnter})

	require.Len(t, ws.calls, 1)
	require.Equal(t, -1, w.expanded)
	require.Contains(t, w.notice, "already answered")
	require.NotContains(t, w.notice, "Answer sent")
}

func TestWatchtowerPanningWithManyCards(t *testing.T) {
	t.Parallel()
	w := newWatchtowerForTest()
	w.SetSnapshot(watchtowerManyTestSnapshot())
	view := drawWatchtower(w, 100, 24)
	layout := w.lastLayout
	innerW, bodyH := w.bodyDims()
	require.True(t, layout.width > innerW || layout.height > bodyH, "many cards make a board bigger than the screen")
	require.Contains(t, view, "canvas", "the footer shows where the viewport is on the canvas")

	// Pan right and down with star's shift+arrow / uppercase letters.
	w.HandleMsg(tea.KeyPressMsg{Code: 'L', Text: "L"})
	require.Greater(t, w.camX, 0, "L pans the canvas right")
	pannedRight := w.camX
	view = drawWatchtower(w, 100, 24)
	require.Contains(t, view, "canvas")

	w.HandleMsg(tea.KeyPressMsg{Code: 'J', Text: "J"})
	require.GreaterOrEqual(t, w.camY, 0)
	pannedY := w.camY
	w.HandleMsg(tea.KeyPressMsg{Code: 'H', Text: "H"})
	require.Less(t, w.camX, pannedRight, "H pans the canvas back left")
	w.HandleMsg(tea.KeyPressMsg{Code: 'K', Text: "K"})
	require.LessOrEqual(t, w.camY, pannedY)

	// Panning clamps at the board edge.
	for i := 0; i < 50; i++ {
		w.HandleMsg(tea.KeyPressMsg{Code: 'L', Text: "L"})
		w.HandleMsg(tea.KeyPressMsg{Code: 'J', Text: "J"})
	}
	require.LessOrEqual(t, w.camX, max(0, layout.width-innerW))
	require.LessOrEqual(t, w.camY, max(0, layout.height-bodyH))

	// Moving the selection to a card past the edge pans the canvas to it.
	drawWatchtower(w, 100, 24)
	layout = w.lastLayout
	innerW, bodyH = w.bodyDims()
	require.True(t, layout.width > innerW || layout.height > bodyH)
	far := layout.cards[len(layout.cards)-1]
	w.selectCard(far.index)
	w.needReveal = true
	drawWatchtower(w, 100, 24)
	shown := findCard(t, w.lastLayout, far.index)
	require.GreaterOrEqual(t, shown.x-w.camX, 0)
	require.GreaterOrEqual(t, shown.y-w.camY, 0)
	require.LessOrEqual(t, shown.x-w.camX+shown.w, innerW)
	require.LessOrEqual(t, shown.y-w.camY+shown.h, bodyH)
}

func watchtowerManyTestSnapshot() watchtower.Snapshot {
	now := time.Now()
	snap := watchtower.Snapshot{SignedIn: true, Machine: "here", At: now}
	states := []watchtower.State{
		watchtower.StateWaiting, watchtower.StateRunning, watchtower.StateDone,
		watchtower.StateFailed, watchtower.StateRunning, watchtower.StateStopped,
	}
	for i := 0; i < 30; i++ {
		id := "agent-" + string(rune('A'+i%26)) + "-" + shortID(string(rune('0'+i/26)))
		state := states[i%len(states)]
		row := watchtower.Session{
			ID:       id,
			ThreadID: "thread-" + id,
			Title:    "Work item " + string(rune('A'+i%26)),
			Prompt:   "Work on the assigned task and report the result.",
			Project:  "github.com/genlabsai/star",
			Source:   "cloud",
			Machine:  "deca cloud",
			Model:    "deca-2.6-mini",
			State:    state,
			RunID:    "run-" + id,
			Recent:   []watchtower.Event{{At: now.Add(-time.Duration(i) * time.Minute), Role: "assistant", Text: "Working on it."}},
		}
		if state == watchtower.StateWaiting {
			row.Question = &question.Request{
				ID:        "batch-" + id,
				SessionID: id,
				Questions: []question.Question{{ID: "q", Type: question.TypeYesNo, Text: "Go ahead?"}},
			}
		}
		if row.Active() {
			row.StartedAt = now.Add(-time.Duration(i+1) * 17 * time.Second)
			row.LastActivity = now
		} else {
			row.StartedAt = now.Add(-time.Duration(i+3) * time.Minute)
			row.EndedAt = now.Add(-time.Duration(i+1) * time.Minute)
			row.LastActivity = row.EndedAt
		}
		snap.Sessions = append(snap.Sessions, row)
	}
	return snap
}

func cloudQuestionSnapshot(runID, role string) watchtower.Snapshot {
	now := time.Now()
	q := &cloud.HubQuestion{
		ID:     "q-1",
		Method: "session/request_permission",
		Prompt: "Should the fix also cover the refresh route?",
		Options: []cloud.HubQuestionOption{
			{ID: "yes", Label: "Yes, cover refresh too"},
			{ID: "no", Label: "No, keep it small"},
		},
	}
	row := watchtower.Session{
		ID: "cloud-ask", ThreadID: "thread-ask", Title: "Cloud asks",
		Source: "cloud", Machine: "deca cloud", Model: "deca-2.5-mini",
		State: watchtower.StateWaiting, RunID: runID,
		HubQuestion: q,
		Question:    watchtower.QuestionFromHub(q, "thread-ask", runID),
		StartedAt:   now.Add(-time.Minute), LastActivity: now,
	}
	row.Access.Role = role
	return watchtower.Snapshot{SignedIn: true, Machine: "here", At: now, Sessions: []watchtower.Session{row}}
}

func newWatchtowerWithHub(t *testing.T, baseURL string) *Watchtower {
	t.Helper()
	s := styles.CharmtonePantera()
	com := &common.Common{Styles: &s}
	svc := watchtower.New(nil, nil, "here", "", "")
	svc.SetHubClient(cloud.NewClient(baseURL, "test-key", ""))
	return newWatchtower(com, svc)
}

func answerCloudCard(t *testing.T, w *Watchtower) tea.Msg {
	t.Helper()
	selectWatchtowerTitle(t, w, 140, 45, "Cloud asks")
	action := w.HandleMsg(tea.KeyPressMsg{Code: tea.KeyEnter})
	require.Nil(t, action, "enter on a cloud question expands the card")
	require.NotNil(t, w.form)
	require.Equal(t, 0, w.expanded)

	// Pick the first choice and submit it.
	w.HandleMsg(tea.KeyPressMsg{Code: '1', Text: "1"})
	action = w.HandleMsg(tea.KeyPressMsg{Code: tea.KeyEnter})
	require.Contains(t, w.notice, "Sending", "the card says sending while the answer is on its way")
	require.True(t, w.sending)
	require.Contains(t, drawWatchtower(w, 140, 45), "Sending answer")
	ac, ok := action.(ActionCmd)
	require.True(t, ok, "the answer sends as a command")
	require.NotNil(t, ac.Cmd)
	return ac.Cmd()
}

func TestWatchtowerAnswersCloudRunQuestionFromCard(t *testing.T) {
	t.Parallel()
	var mu sync.Mutex
	var gotPath string
	var gotBody map[string]any
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body, _ := io.ReadAll(r.Body)
		mu.Lock()
		gotPath = r.URL.Path
		_ = json.Unmarshal(body, &gotBody)
		mu.Unlock()
		_, _ = w.Write([]byte(`{"ok":true,"event":{"kind":"action","payload":{"actor":{"user_id":"test@local.test"}}}}`))
	}))
	defer srv.Close()

	w := newWatchtowerWithHub(t, srv.URL)
	w.SetSnapshot(cloudQuestionSnapshot("run-4", "member"))
	msg := answerCloudCard(t, w)
	w.HandleMsg(msg)

	mu.Lock()
	defer mu.Unlock()
	require.Equal(t, "/deca/v1/threads/thread-ask/answer", gotPath,
		"a waiting card for a thread with an active run answers through the thread route")
	require.Equal(t, "yes", gotBody["answer"])
	require.Equal(t, "accept", gotBody["action"])
	require.False(t, w.sending)
	require.Equal(t, -1, w.expanded, "the card closes once the run takes the answer")
	require.Contains(t, w.notice, "Answered")
	require.Contains(t, w.notice, "test@local.test")
	require.Contains(t, drawWatchtower(w, 140, 45), "Answered")
}

func TestWatchtowerAnswersCloudThreadQuestionFromCard(t *testing.T) {
	t.Parallel()
	var mu sync.Mutex
	var gotPath string
	var gotBody map[string]any
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body, _ := io.ReadAll(r.Body)
		mu.Lock()
		gotPath = r.URL.Path
		_ = json.Unmarshal(body, &gotBody)
		mu.Unlock()
		_, _ = w.Write([]byte(`{"ok":true}`))
	}))
	defer srv.Close()

	w := newWatchtowerWithHub(t, srv.URL)
	w.SetSnapshot(cloudQuestionSnapshot("", "member"))
	msg := answerCloudCard(t, w)
	w.HandleMsg(msg)

	mu.Lock()
	defer mu.Unlock()
	require.Equal(t, "/deca/v1/threads/thread-ask/answer", gotPath,
		"a question with no run id uses the thread answer route")
	require.Equal(t, "yes", gotBody["answer"])
	require.Contains(t, w.notice, "Answered")
}

func TestWatchtowerReadOnlyQuestionShowsReadOnly(t *testing.T) {
	t.Parallel()
	w := newWatchtowerWithHub(t, "http://127.0.0.1:1")
	w.SetSnapshot(cloudQuestionSnapshot("run-9", "viewer"))
	view := drawWatchtower(w, 140, 45)
	require.Contains(t, view, "read-only · you cannot answer")

	selectWatchtowerTitle(t, w, 140, 45, "Cloud asks")
	action := w.HandleMsg(tea.KeyPressMsg{Code: tea.KeyEnter})
	require.Nil(t, action)
	require.Nil(t, w.form, "a read-only question does not open an answer form")
	require.Equal(t, -1, w.expanded)
	require.Contains(t, w.notice, "read-only")
}

func TestWatchtowerCloudAnswerFailureShowsPlainReason(t *testing.T) {
	t.Parallel()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusForbidden)
		_, _ = w.Write([]byte(`{"error":"viewer cannot answer"}`))
	}))
	defer srv.Close()

	w := newWatchtowerWithHub(t, srv.URL)
	w.SetSnapshot(cloudQuestionSnapshot("run-7", "member"))
	msg := answerCloudCard(t, w)
	w.HandleMsg(msg)

	require.False(t, w.sending)
	require.Equal(t, -1, w.expanded)
	require.Contains(t, w.notice, "Could not send the answer")
	require.Contains(t, w.notice, "read-only")
	require.NotContains(t, w.notice, "HTTP 403")
	require.Contains(t, drawWatchtower(w, 140, 45), "read-only · you cannot answer")
}

func TestWatchtowerEmptyStateAndLiveTick(t *testing.T) {
	t.Parallel()
	w := newWatchtowerForTest()
	w.SetSnapshot(watchtower.Snapshot{SignedIn: true, Machine: "here", At: time.Now()})
	view := drawWatchtower(w, 80, 24)
	require.Contains(t, view, "Nothing is running right now.")
	require.Contains(t, view, "/watchtower")

	before := w.tickFrame
	action := w.HandleMsg(watchtowerTickMsg{})
	require.IsType(t, ActionCmd{}, action, "the animation tick keeps the screen live")
	require.Greater(t, w.tickFrame, before)
}
