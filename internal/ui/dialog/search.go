package dialog

import (
	"context"
	"database/sql"
	"errors"
	"image"
	"strconv"
	"strings"
	"time"

	"charm.land/bubbles/v2/help"
	"charm.land/bubbles/v2/key"
	"charm.land/bubbles/v2/textinput"
	tea "charm.land/bubbletea/v2"
	"github.com/charmbracelet/crush/internal/search"
	"github.com/charmbracelet/crush/internal/ui/common"
	"github.com/charmbracelet/crush/internal/ui/list"
	uv "github.com/charmbracelet/ultraviolet"
	"github.com/charmbracelet/x/ansi"
)

// SearchID is the identifier for the search dialog.
const SearchID = "search"

const (
	// searchMinQueryLen is the shortest query worth running.
	searchMinQueryLen = 3
	// searchDebounce is how long the query must sit still before it is
	// searched, so typing a word runs one search instead of one per key.
	searchDebounce = 150 * time.Millisecond
	// searchResultLimit caps the ranked hits fetched per search. The dialog
	// shows a short page of them and reveals more on request.
	searchResultLimit = 60
	// searchPageSize is the short first page. A few good matches are easier
	// to pick from than a wall of rows.
	searchPageSize = 8
	// searchHint is what the dialog says before anything is typed.
	searchHint = "Search every session: your messages, the agent's answers, the commands it ran and your cloud sessions."
)

// searchDebounceMsg fires once the query has been quiet for
// [searchDebounce].
type searchDebounceMsg struct {
	generation uint64
	query      string
}

// searchResultsMsg carries the outcome of a search run off the Update
// goroutine.
type searchResultsMsg struct {
	generation uint64
	response   search.Response
	err        error
}

// messageSearcher is implemented by workspaces that can search message
// history. It is intentionally optional so that workspaces without search
// support do not have to implement it.
type messageSearcher interface {
	SearchMessages(ctx context.Context, query string, opts search.SearchOpts) ([]search.Result, error)
}

// sessionSearcher is implemented by workspaces that can search local and
// cloud sessions together and say what the cloud half did. A workspace that
// only implements [messageSearcher] still works, without the cloud report.
type sessionSearcher interface {
	SearchSessions(ctx context.Context, query string, opts search.SearchOpts) (search.Response, error)
}

// SearchDialog is a dialog for searching across sessions.
type SearchDialog struct {
	com  *common.Common
	help help.Model
	list *list.FilterableList

	input textinput.Model

	// searchGeneration identifies the latest query. Results and debounce
	// ticks carrying an older generation are stale, so they are dropped
	// instead of overwriting the newer query's results.
	searchGeneration uint64

	// results is every ranked hit the last search returned; page is how many
	// of them are shown. Tab reveals more, so the list stays short but the
	// rest is one key away.
	results []search.Result
	page    int
	// cloud is what the cloud half of the last search did.
	cloud search.CloudStatus

	bodyArea image.Rectangle
	errText  string
	// noteText says what narrowed the search, how many hits are hidden, and
	// what the search does not cover, so an empty cloud side never reads as
	// "nothing matched there".
	noteText string
	// noticeText explains an empty list: nothing matched, or every word was
	// too common to search.
	noticeText string

	keyMap struct {
		Select   key.Binding
		Next     key.Binding
		Previous key.Binding
		UpDown   key.Binding
		More     key.Binding
		Close    key.Binding
	}
}

// ShortHelp implements help.KeyMap.
func (s *SearchDialog) ShortHelp() []key.Binding {
	return []key.Binding{s.keyMap.Select, s.keyMap.UpDown, s.keyMap.More, s.keyMap.Close}
}

// FullHelp implements help.KeyMap.
func (s *SearchDialog) FullHelp() [][]key.Binding {
	return [][]key.Binding{s.ShortHelp()}
}

var _ Dialog = (*SearchDialog)(nil)

// NewSearch creates a new search dialog.
func NewSearch(com *common.Common) (*SearchDialog, error) {
	s := &SearchDialog{
		com:  com,
		page: searchPageSize,
	}

	helpModel := help.New()
	helpModel.Styles = com.Styles.DialogHelpStyles()
	s.help = helpModel

	s.list = list.NewFilterableList()
	// One blank line between rows, so three hits read as three rows and not
	// as one block of text.
	s.list.SetGap(1)
	s.list.Focus()

	s.input = textinput.New()
	s.input.SetVirtualCursor(false)
	s.input.Placeholder = "Search every session..."
	s.input.SetStyles(com.Styles.TextInput)
	s.input.Focus()

	s.keyMap.Select = key.NewBinding(
		key.WithKeys("enter", "ctrl+y"),
		key.WithHelp("enter", "open"),
	)
	s.keyMap.Next = key.NewBinding(
		key.WithKeys("down", "ctrl+n"),
		key.WithHelp("↓", "next"),
	)
	s.keyMap.Previous = key.NewBinding(
		key.WithKeys("up", "ctrl+p"),
		key.WithHelp("↑", "prev"),
	)
	s.keyMap.UpDown = key.NewBinding(
		key.WithKeys("up", "down"),
		key.WithHelp("↑↓", "choose"),
	)
	s.keyMap.More = key.NewBinding(
		key.WithKeys("tab"),
		key.WithHelp("tab", "more"),
	)
	s.keyMap.Close = CloseKey

	s.noteText = searchHint
	return s, nil
}

// ID implements Dialog.
func (s *SearchDialog) ID() string {
	return SearchID
}

// scheduleSearch invalidates any in-flight search and starts a debounced one
// for the current query. It returns nil when the query is too short to run.
func (s *SearchDialog) scheduleSearch() tea.Cmd {
	s.searchGeneration++
	generation := s.searchGeneration
	s.noticeText = ""

	query := strings.TrimSpace(s.input.Value())
	if len(query) < searchMinQueryLen {
		s.errText = ""
		s.results = nil
		s.page = searchPageSize
		s.list.SetItems()
		s.noteText = searchHint
		return nil
	}

	return tea.Tick(searchDebounce, func(time.Time) tea.Msg {
		return searchDebounceMsg{generation: generation, query: query}
	})
}

// searchCmd searches the workspace off the Update goroutine and reports the
// results back as a [searchResultsMsg].
func (s *SearchDialog) searchCmd(searcher messageSearcher, generation uint64, query string) tea.Cmd {
	return func() tea.Msg {
		results, err := searcher.SearchMessages(
			context.Background(), query, search.SearchOpts{Limit: searchResultLimit},
		)
		return searchResultsMsg{
			generation: generation,
			response:   search.Response{Results: results, Cloud: search.CloudStatus{Status: search.CloudSkipped}},
			err:        err,
		}
	}
}

// searchSessionsCmd searches local and cloud sessions off the Update
// goroutine and reports the results and the cloud status back.
func (s *SearchDialog) searchSessionsCmd(searcher sessionSearcher, generation uint64, query string) tea.Cmd {
	return func() tea.Msg {
		response, err := searcher.SearchSessions(
			context.Background(), query, search.SearchOpts{Limit: searchResultLimit},
		)
		return searchResultsMsg{generation: generation, response: response, err: err}
	}
}

// Cursor returns the cursor position relative to the dialog.
func (s *SearchDialog) Cursor() *tea.Cursor {
	return InputCursor(s.com.Styles, s.input.Cursor())
}

// HandleMsg implements Dialog.
func (s *SearchDialog) HandleMsg(msg tea.Msg) Action {
	switch msg := msg.(type) {
	case tea.KeyPressMsg:
		switch {
		case key.Matches(msg, s.keyMap.Close):
			return ActionClose{}
		case key.Matches(msg, s.keyMap.Select):
			if item := s.list.SelectedItem(); item != nil {
				si, ok := item.(*SearchItem)
				if !ok {
					return nil
				}
				return ActionSearchJumpToMessage{
					SessionID: si.SessionID,
					MessageID: si.MessageID,
					Source:    si.Source,
					Title:     si.SessionTitle,
					Project:   si.Project,
					Time:      si.Time,
				}
			}
		case key.Matches(msg, s.keyMap.More):
			// Reveal the next page of matches without a new search.
			if s.page < len(s.results) {
				s.page = min(s.page+searchPageSize, len(s.results))
				s.fillPage()
				s.updateNote()
			}
		case key.Matches(msg, s.keyMap.Previous):
			s.list.Focus()
			if s.list.IsSelectedFirst() {
				s.list.SelectLast()
			} else {
				s.list.SelectPrev()
			}
			s.list.ScrollToSelected()
		case key.Matches(msg, s.keyMap.Next):
			s.list.Focus()
			if s.list.IsSelectedLast() {
				s.list.SelectFirst()
			} else {
				s.list.SelectNext()
			}
			s.list.ScrollToSelected()
		default:
			prevValue := s.input.Value()
			var cmd tea.Cmd
			s.input, cmd = s.input.Update(msg)
			if s.input.Value() != prevValue {
				cmd = tea.Batch(cmd, s.scheduleSearch())
			}
			return ActionCmd{Cmd: cmd}
		}

	case searchDebounceMsg:
		if msg.generation != s.searchGeneration {
			return nil
		}
		// The query decides the filters and the words, and a query of
		// nothing but common words has nothing to search. Say so instead
		// of returning the whole archive.
		parsed := search.ParseQuery(msg.query, time.Now())
		if parsed.AllCommon {
			s.results = nil
			s.list.SetItems()
			s.noticeText = "Every word there is a common word. Add a word that carries meaning."
			s.noteText = ""
			return nil
		}
		s.noteText = searchFilterNote(parsed)
		if searcher, ok := s.com.Workspace.(sessionSearcher); ok {
			return ActionCmd{Cmd: s.searchSessionsCmd(searcher, msg.generation, msg.query)}
		}
		searcher, ok := s.com.Workspace.(messageSearcher)
		if !ok {
			s.errText = "Search is unavailable in this workspace."
			s.noteText = ""
			s.list.SetItems()
			return nil
		}
		return ActionCmd{Cmd: s.searchCmd(searcher, msg.generation, msg.query)}

	case searchResultsMsg:
		if msg.generation != s.searchGeneration {
			return nil
		}
		if msg.err != nil {
			s.errText = searchErrorText(msg.err)
			s.list.SetItems()
			return nil
		}
		s.errText = ""
		s.results = msg.response.Results
		s.cloud = msg.response.Cloud
		s.page = searchPageSize
		s.fillPage()
		if s.list.Len() > 0 {
			s.list.SetSelected(0)
			s.list.ScrollToTop()
		}
		if len(s.results) == 0 {
			s.noticeText = "No session matches that. Try fewer words, or a word you remember."
		} else {
			s.noticeText = ""
		}
		s.updateNote()

	case common.CoalescedWheelMsg:
		if image.Pt(msg.Mouse.X, msg.Mouse.Y).In(s.bodyArea) {
			s.list.ScrollBy(int(msg.DeltaY))
		}
	}
	return nil
}

// fillPage shows the first s.page ranked hits.
func (s *SearchDialog) fillPage() {
	shown := s.results
	if len(shown) > s.page {
		shown = shown[:s.page]
	}
	s.list.SetItems(newSearchItems(s.com.Styles, shown)...)
}

// updateNote says how many matches are hidden and what the search does not
// cover.
func (s *SearchDialog) updateNote() {
	parts := make([]string, 0, 3)
	if filters := searchFilterNote(search.ParseQuery(s.input.Value(), time.Now())); filters != "" {
		parts = append(parts, filters)
	}
	if hidden := len(s.results) - min(s.page, len(s.results)); hidden > 0 {
		parts = append(parts, pluralText(hidden, "more match", "more matches")+" · tab shows them")
	}
	if s.cloud.Detail != "" {
		parts = append(parts, s.cloud.Detail)
	}
	if s.cloud.Status == search.CloudOK {
		parts = append(parts, "cloud sessions searched")
	}
	s.noteText = strings.Join(parts, " · ")
}

// searchErrorText turns a search failure into what the dialog shows. A
// database that is closed or not connected yet means search is not ready, not
// that the query is broken, so it gets one plain sentence instead of raw SQL.
func searchErrorText(err error) string {
	if errors.Is(err, sql.ErrConnDone) || errors.Is(err, context.Canceled) || errors.Is(err, context.DeadlineExceeded) ||
		strings.Contains(strings.ToLower(err.Error()), "database is closed") {
		return "Search is not ready yet. Try again in a moment."
	}
	return "Search unavailable: " + err.Error()
}

// searchFilterNote names the filters a query carries, so a narrowed list never
// looks like a broken search.
func searchFilterNote(q search.Query) string {
	var parts []string
	if q.Since > 0 {
		parts = append(parts, "since "+search.SinceValue(q.Since))
	}
	if len(q.Sources) > 0 && (len(q.Sources) != 1 || q.Sources[0] != search.SourceLocal) {
		parts = append(parts, "source "+strings.Join(q.Sources, ","))
	}
	if q.Project != "" {
		parts = append(parts, "project "+q.Project)
	}
	return strings.Join(parts, " · ")
}

// pluralText picks the singular or plural form.
func pluralText(n int, one, many string) string {
	if n == 1 {
		return "1 " + one
	}
	return strconv.Itoa(n) + " " + many
}

// Draw implements Dialog.
func (s *SearchDialog) Draw(scr uv.Screen, area uv.Rectangle) *tea.Cursor {
	t := s.com.Styles
	s.bodyArea = area
	// Search takes the room it can: a row carries a part label, a line of
	// context and the session title, and a narrow dialog cuts all three.
	width := max(0, min(defaultDialogMaxWidth+40, area.Dx()-4))
	height := max(0, min(defaultDialogHeight+10, area.Dy()-4))
	innerWidth := width - t.Dialog.View.GetHorizontalFrameSize()

	sizeDialogInput(t, &s.input, innerWidth)
	listHeight, listTotalHeight, _ := sizeDialogList(t, s.list, innerWidth, height)

	cur := s.Cursor()
	rc := NewRenderContext(t, width)
	rc.Title = "Search"

	inputView := t.Dialog.InputPrompt.Render(s.input.View())
	rc.AddPart(inputView)

	// These lines carry the item style's side padding, so they are measured
	// inside it; a line cut to the whole width would wrap its last word onto
	// a second row and push the list down.
	textWidth := max(0, innerWidth-t.Dialog.NormalItem.GetHorizontalFrameSize())
	if s.errText != "" {
		rc.AddPart(t.Dialog.NormalItem.Render(ansi.Truncate(s.errText, textWidth, "…")))
	}
	if s.noticeText != "" {
		rc.AddPart(t.Dialog.NormalItem.Render(ansi.Truncate(s.noticeText, textWidth, "…")))
	}

	// The filters, the hidden matches and what the search does not cover sit
	// directly above the list, so they are visible even when the list is empty.
	if s.noteText != "" {
		rc.AddPart(t.Dialog.NormalItem.Render(ansi.Truncate(s.noteText, textWidth, "…")))
	}

	// A blank line keeps the note from sitting on the first row's shoulders.
	if s.errText != "" || s.noticeText != "" || s.noteText != "" {
		rc.AddPart(" ")
	}

	bodyView := t.Dialog.List.Height(s.list.Height()).Render(s.list.Render())
	bodyView = joinScrollbar(t, bodyView, listHeight, listTotalHeight, listHeight, s.list.Offset())
	rc.AddPart(bodyView)

	rc.Help = renderDialogHelp(t, &s.help, s, innerWidth)
	view := rc.Render()

	DrawCenterCursor(scr, area, view, cur, t.Background)
	return cur
}
