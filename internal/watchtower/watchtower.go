// Package watchtower answers one question: what is running right now,
// here and in the account (GenLabsAI/star#48).
//
// It reads no records of its own. A session is the account's thread, its
// turns are the account's runs, and a helper is the helper_run event the
// coordination layer already writes. Local sessions that never reached
// the account (signed out, or a folder with no git remote) come from the
// session store, so the screen still shows what this machine is doing.
package watchtower

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/charmbracelet/crush/internal/cloud"
	"github.com/charmbracelet/crush/internal/question"
	"github.com/charmbracelet/crush/internal/session"
	"github.com/charmbracelet/crush/internal/threads"
)

// State is what a session or helper is doing now. The account already
// names these states; the screen only colours and sorts them.
type State string

const (
	StateStarting State = "starting"
	StateRunning  State = "running"
	StateWaiting  State = "waiting"
	StateDone     State = "done"
	StateFailed   State = "failed"
	StateStopped  State = "stopped"
)

// Helper is one agent a session dispatched.
type Helper struct {
	ID     string    `json:"id"`
	Name   string    `json:"name"`
	State  State     `json:"state"`
	LastAt time.Time `json:"last_at"`
}

// Event is one readable transcript entry, kept short: the screen shows
// the newest few so a session on another machine stays readable.
type Event struct {
	At   time.Time `json:"at"`
	Kind string    `json:"kind"`
	Role string    `json:"role"`
	Text string    `json:"text"`
}

// Session is one conversation, wherever it runs.
type Session struct {
	// ID is the stable id used by the screen. It is the local session id
	// when the conversation exists on this machine, else the thread id.
	ID string `json:"id"`
	// ThreadID is the account thread, empty for a local-only session.
	ThreadID string `json:"thread_id"`
	// LocalSessionID is set only when this machine owns the conversation,
	// so the screen can open it. Empty means it lives elsewhere.
	LocalSessionID string `json:"local_session_id"`
	Title          string `json:"title"`
	// Prompt is what the session was asked, one line, for the list.
	Prompt  string `json:"prompt"`
	Project string `json:"project"`
	Source  string `json:"source"`
	Machine string `json:"machine"`
	Model   string `json:"model"`
	State   State  `json:"state"`
	// RunID is the newest account run, empty for a local-only session.
	RunID string `json:"run_id"`
	// FailureReason is the plain reason the newest cloud run failed.
	FailureReason string `json:"failure_reason"`
	// EndedAt is when the newest run ended, zero while it still runs.
	EndedAt time.Time `json:"ended_at"`
	// StartedAt is when the newest run started, zero when unknown.
	StartedAt time.Time `json:"started_at"`
	// LastActivity is the newest event, update or end time.
	LastActivity time.Time `json:"last_activity"`
	// Seen is true when the owner already opened this finished run. It is
	// set by the service from the saved seen state, not by the screen.
	Seen bool `json:"seen"`
	// Question is the pending question batch when this agent stopped to
	// ask. Local cards answer it through the workspace; cloud cards answer
	// the same form through the hub.
	Question *question.Request `json:"question"`
	// HubQuestion is the raw cloud question behind Question, kept so the
	// answer can be mapped back to the ACP option id or elicitation field.
	HubQuestion *cloud.HubQuestion `json:"hub_question"`
	// Access is what this account may do in the cloud thread, as the API
	// reports it. An empty Access is the caller's own thread, which may be
	// answered. A viewer is read-only.
	Access threads.Access `json:"access"`
	// Live, Attached, Queued and SteeringSupported come from the cloud
	// thread's state route when a hub client is available.
	Live              bool     `json:"live"`
	Attached          bool     `json:"attached"`
	Queued            []string `json:"queued"`
	SteeringSupported bool     `json:"steering_supported"`
	Helpers           []Helper `json:"helpers"`
	// Recent is newest first, for the view of another machine.
	Recent []Event `json:"recent"`
}

// OnThisMachine reports whether the session can be opened from here.
func (s Session) OnThisMachine() bool { return s.LocalSessionID != "" }

// Active reports whether the agent is still going or is waiting on a person.
func (s Session) Active() bool { return activeState(s.State) }

// MayAnswer reports whether this account may answer a question on the session.
// Local cards belong to this machine, so they may always be answered here.
func (s Session) MayAnswer() bool {
	if s.ThreadID == "" {
		return true
	}
	return s.Access.CanAnswer()
}

// Snapshot is everything the screen draws at one moment.
type Snapshot struct {
	Sessions []Session `json:"sessions"`
	SignedIn bool      `json:"signed_in"`
	Machine  string    `json:"machine"`
	At       time.Time `json:"at"`
	// UnreadCount is the account's unread thread count for this device. It
	// is zero when the account has no unread route yet.
	UnreadCount int `json:"unread_count"`
	// AccountErr says why account records could not be read. Sessions then
	// holds what this machine knows.
	AccountErr string `json:"account_err"`
}

// Account is the slice of the threads API the screen needs. It is
// satisfied by *threads.Client, the same client that writes the records.
type Account interface {
	ListThreads(ctx context.Context, projectKey, state string) ([]threads.Thread, error)
	ListRuns(ctx context.Context, state, machine string) ([]threads.Run, error)
	GetThread(ctx context.Context, threadID string, events int) (threads.Snapshot, error)
}

// UnreadAccount is the optional account slice for seen points and unread
// counts. *threads.Client implements it. Older test doubles that only
// implement Account keep working with no unread badges.
type UnreadAccount interface {
	UnreadThreads(ctx context.Context, deviceID string) (threads.Unread, error)
	MarkThreadSeen(ctx context.Context, deviceID, threadID, seenAt string) error
}

// Local is what this machine knows about its own sessions.
type Local interface {
	ListSessions(ctx context.Context) ([]session.Session, error)
	Busy(sessionID string) bool
}

// Service builds snapshots. It keeps the newest events per thread so a
// refresh does not ask the account for every transcript on every tick.
type Service struct {
	// mu serializes refreshes, so a screen left open never runs two and
	// races its event cache.
	mu sync.Mutex

	account  Account
	local    Local
	machine  string
	deviceID string
	// cursors is the recorder's folder of session-to-thread cursors.
	cursors string
	// seenPath is the file that keeps which runs the owner already
	// looked at, so unread means new activity since that look.
	seenPath string
	seen     map[string]string
	// firstLook is true until the first successful refresh has saved a
	// baseline, so a first-ever look never marks every session unread.
	firstLook bool

	events   map[string]cachedEvents
	eventsMu sync.Mutex
	inFlight map[string]bool
	// pending returns the question batches waiting on this machine, so a
	// local session that stopped to ask shows as waiting and can be
	// answered from the screen.
	pending func() []question.Request
	// hub reads the cloud thread state and question. Nil when signed out.
	hub *cloud.Client
	// hubStates caches each active thread's hub state for a moment so a
	// two-second refresh does not ask twice.
	hubStates   map[string]cachedHubState
	hubFetchCur int
	// lastAccount is the last account list that was read, kept so a
	// dropped request shows the last known truth instead of a half-empty
	// screen.
	lastAccount []Session
	// lastRuns is the last run list that was read, so a dropped request
	// keeps each session's state instead of resetting it to the thread's
	// own "active" mark.
	lastRuns map[string][]threads.Run
	// fetchCursor rotates which stale threads are read next, so every
	// thread fills in over a few refreshes instead of the same first few.
	fetchCursor int
}

type cachedEvents struct {
	at     time.Time
	events []threads.Event
	run    []threads.Run
}

type cachedHubState struct {
	at    time.Time
	state cloud.HubState
	err   string
}

// eventWant is one thread whose events a refresh may read.
type eventWant struct {
	id     string
	active bool
}

// How stale a thread's events may be before a refresh asks again. An
// active thread is watched closely; a finished one rarely changes.
const (
	activeEventsAge  = 8 * time.Second
	idleEventsAge    = 60 * time.Second
	maxEventsFetches = 4
	// eventWorkers bounds how many transcripts are read at once, so the
	// first refresh is quick without flooding the API.
	eventWorkers = 4
	// recentEvents is the transcript window kept for the read-only view.
	recentEvents = 60
)

// eventSlots bounds how many transcript reads run at once.
var eventSlots = make(chan struct{}, eventWorkers)

// New builds a service over the account and this machine. seenPath is
// the file that remembers finished runs the owner already opened.
func New(account Account, local Local, machine, cursors, seenPath string) *Service {
	if strings.TrimSpace(machine) == "" {
		machine, _ = os.Hostname()
	}
	deviceID := ""
	if strings.TrimSpace(cursors) != "" {
		deviceID = threads.EnsureDeviceID(cursors)
	}
	s := &Service{
		account:   account,
		local:     local,
		machine:   machine,
		deviceID:  deviceID,
		cursors:   cursors,
		seenPath:  seenPath,
		seen:      map[string]string{},
		events:    map[string]cachedEvents{},
		hubStates: map[string]cachedHubState{},
		inFlight:  map[string]bool{},
	}
	if account != nil {
		if apiKey := strings.TrimSpace(os.Getenv("DECA_API_KEY")); apiKey != "" || cloud.SessionCredential() != "" {
			s.hub = cloud.NewClient(cloud.APIBaseURL(), apiKey, "")
		}
	}
	s.loadSeen()
	return s
}

// SetHubClient lets tests replace the cloud hub client.
func (s *Service) SetHubClient(client *cloud.Client) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.hub = client
}

// Hub returns the hub client the screen uses for a cloud thread's live view.
func (s *Service) Hub() *cloud.Client { return s.hub }

// SetPendingProvider gives the service a way to read this machine's pending
// question batches. Without one, waiting can only come from the account.
func (s *Service) SetPendingProvider(fn func() []question.Request) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.pending = fn
}

// loadSeen reads the saved seen state. A missing or broken file means
// this is the first-ever look, so the first refresh saves a baseline.
func (s *Service) loadSeen() {
	s.firstLook = true
	if s.seenPath == "" {
		return
	}
	data, err := os.ReadFile(s.seenPath)
	if err != nil {
		return
	}
	var seen map[string]string
	if err := json.Unmarshal(data, &seen); err != nil || seen == nil {
		return
	}
	s.seen = seen
	s.firstLook = false
}

// saveSeenLocked writes the seen state to disk. The caller holds s.mu.
func (s *Service) saveSeenLocked() {
	if s.seenPath == "" {
		return
	}
	data, err := json.MarshalIndent(s.seen, "", "  ")
	if err != nil {
		return
	}
	if err := os.MkdirAll(filepath.Dir(s.seenPath), 0o755); err != nil {
		return
	}
	tmp := s.seenPath + ".tmp"
	if err := os.WriteFile(tmp, data, 0o644); err != nil {
		return
	}
	_ = os.Rename(tmp, s.seenPath)
}

// MarkSeen records that the owner opened this agent, so its finished run
// is no longer unread until something new happens on it. Account threads
// record the seen point on the account for this device; local-only
// sessions keep the local seen file.
func (s *Service) MarkSeen(sess Session) {
	if sess.ThreadID != "" {
		ua, ok := s.account.(UnreadAccount)
		deviceID := s.deviceID
		threadID := sess.ThreadID
		if ok && deviceID != "" {
			seenAt := time.Now().UTC().Format(time.RFC3339Nano)
			go func() {
				ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
				defer cancel()
				_ = ua.MarkThreadSeen(ctx, deviceID, threadID, seenAt)
			}()
		}
		return
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.seen == nil {
		s.seen = map[string]string{}
	}
	s.seen[sess.ID] = seenSig(sess)
	s.saveSeenLocked()
}

// seenSig names one finished run. A new run or a new finish time is a new
// run the owner has not looked at yet.
func seenSig(sess Session) string {
	if sess.RunID != "" {
		return sess.RunID + ":" + string(sess.State)
	}
	return fmt.Sprintf("%s:%d", sess.State, sess.LastActivity.Unix())
}

// AccountFromEnv builds the account client from the same credential the
// recorder and the cloud client use. It returns a nil interface when signed
// out, so the screen quietly shows this machine alone.
func AccountFromEnv() Account {
	sessionID := cloud.SessionCredential()
	apiKey := strings.TrimSpace(os.Getenv("DECA_API_KEY"))
	if sessionID == "" && apiKey == "" {
		return nil
	}
	return threads.NewClient(cloud.APIBaseURL(), sessionID, apiKey)
}

// sleepCtx waits, returning false when the context ends first.
func sleepCtx(ctx context.Context, d time.Duration) bool {
	t := time.NewTimer(d)
	defer t.Stop()
	select {
	case <-t.C:
		return true
	case <-ctx.Done():
		return false
	}
}

// Machine is the name a session on this machine carries.
func (s *Service) Machine() string { return s.machine }

// Refresh builds one snapshot. A failure to read the account is reported
// in the snapshot, never as an empty screen.
func (s *Service) Refresh(ctx context.Context) Snapshot {
	s.mu.Lock()
	defer s.mu.Unlock()

	out := Snapshot{Machine: s.machine, At: time.Now()}
	var localSessions []session.Session
	if s.local != nil {
		localSessions, _ = s.local.ListSessions(ctx)
	}
	byThread := map[string]Session{}
	var accountRows []Session
	var accountThreads []threads.Thread
	var runsByThread map[string][]threads.Run

	var unreadReady bool
	var unread threads.Unread
	var unreadErr error
	if s.account != nil {
		out.SignedIn = true
		// The thread list, the run list and the unread count do not
		// depend on each other, so start all three together. Each read
		// keeps its own timeout and retry rules.
		type threadsRes struct {
			list []threads.Thread
			err  string
		}
		type runsRes struct {
			list []threads.Run
			err  error
		}
		type unreadRes struct {
			unread threads.Unread
			err    error
		}
		threadsCh := make(chan threadsRes, 1)
		runsCh := make(chan runsRes, 1)
		go func() {
			list, errMsg := s.listThreads(ctx)
			threadsCh <- threadsRes{list: list, err: errMsg}
		}()
		go func() {
			list, err := s.listRuns(ctx)
			runsCh <- runsRes{list: list, err: err}
		}()
		unreadCh := make(chan unreadRes, 1)
		ua, hasUnread := s.account.(UnreadAccount)
		wantUnread := hasUnread && s.deviceID != ""
		if wantUnread {
			go func() {
				callCtx, cancel := context.WithTimeout(ctx, 20*time.Second)
				defer cancel()
				result, err := ua.UnreadThreads(callCtx, s.deviceID)
				unreadCh <- unreadRes{unread: result, err: err}
			}()
		}

		tr := <-threadsCh
		accountThreads, out.AccountErr = tr.list, tr.err
		rr := <-runsCh
		if out.AccountErr == "" {
			if rr.err != nil {
				out.AccountErr = rr.err.Error()
				runsByThread = s.lastRuns
			} else {
				runsByThread = groupRuns(rr.list)
				s.lastRuns = runsByThread
			}
			s.refreshEvents(ctx, accountThreads, runsByThread)
			for _, thread := range accountThreads {
				if isInternalThread(thread.Title) {
					continue
				}
				accountRows = append(accountRows, s.sessionFromThread(thread, runsByThread[thread.ID]))
			}
			s.refreshHub(ctx, accountRows)
			s.lastAccount = append([]Session(nil), accountRows...)
		} else {
			accountRows = append([]Session(nil), s.lastAccount...)
		}
		if wantUnread {
			ur := <-unreadCh
			unread, unreadErr = ur.unread, ur.err
			unreadReady = true
		}
	}
	for _, row := range accountRows {
		byThread[row.ThreadID] = row
	}

	cursor := s.readCursors()
	for _, sess := range localSessions {
		sess := sess
		if sess.ParentSessionID != "" || isInternalSession(sess.ID) {
			continue
		}
		if threadID := cursor[sess.ID]; threadID != "" {
			if row, ok := byThread[threadID]; ok {
				row.LocalSessionID = sess.ID
				row.ID = sess.ID
				if row.Title == "" || row.Title == "Untitled Session" {
					row.Title = firstNonEmpty(sess.Title, row.Title)
				}
				if s.local.Busy(sess.ID) && row.State != StateWaiting {
					row.State = StateRunning
					row.LastActivity = newestTime(row.LastActivity, time.Now())
				}
				byThread[threadID] = row
				continue
			}
		}
		byThread["local:"+sess.ID] = s.sessionFromLocal(sess, localSessions)
	}

	if s.pending != nil {
		pending := s.pending()
		for key, row := range byThread {
			if row.LocalSessionID == "" {
				continue
			}
			for i := range pending {
				if pending[i].SessionID != row.LocalSessionID {
					continue
				}
				req := pending[i]
				if row.Question == nil {
					row.Question = &req
				}
				row.State = StateWaiting
				row.LastActivity = newestTime(row.LastActivity, time.Now())
				break
			}
			byThread[key] = row
		}
	}

	// Account threads read their unread state from the account's seen
	// points for this device. Local-only sessions keep the local baseline.
	unreadSet := map[string]bool{}
	if out.AccountErr == "" && unreadReady && unreadErr == nil {
		for _, item := range unread.Threads {
			if item.ThreadID != "" {
				unreadSet[item.ThreadID] = true
			}
		}
		out.UnreadCount = unread.Count
		if out.UnreadCount == 0 {
			out.UnreadCount = len(unreadSet)
		}
	}

	// The first-ever look saves what already exists as the baseline for
	// local-only sessions. Account threads get that baseline on the account.
	if s.firstLook && out.AccountErr == "" {
		for id, row := range byThread {
			if row.ThreadID == "" {
				s.seen[id] = seenSig(row)
			}
		}
		s.firstLook = false
		s.saveSeenLocked()
	}
	for _, row := range byThread {
		if row.ThreadID != "" {
			row.Seen = !unreadSet[row.ThreadID]
		} else {
			row.Seen = !row.Active() && s.seen[row.ID] == seenSig(row)
		}
		out.Sessions = append(out.Sessions, row)
	}
	sortSessions(out.Sessions)
	return out
}

// refreshHub reads each active thread's live state from the hub so a card
// shows a pending cloud question, queued prompts and the real running
// state. A finished thread keeps its recorded state and costs no call.
func (s *Service) refreshHub(ctx context.Context, rows []Session) {
	if s.hub == nil {
		return
	}
	var wants []int
	for i := range rows {
		row := &rows[i]
		if row.ThreadID == "" {
			continue
		}
		cached, ok := s.hubStates[row.ThreadID]
		cacheAge := 1500 * time.Millisecond
		if ok && !activeState(normalizeState(cached.state.State)) &&
			len(cached.state.QueuedPrompts) == 0 && cloud.ParseHubQuestion(cached.state.PendingQuestion) == nil {
			// A failed thread is read for its failure reason, which does not
			// change once the run is over. A thread with no run and no live
			// state has nothing to watch either; a new run shows up in the
			// run list on its own. Keep both answers for the idle window.
			if row.State == StateFailed {
				cacheAge = idleEventsAge
			}
			if row.State == StateStarting && !cached.state.Live && cached.state.RunID == "" {
				cacheAge = idleEventsAge
			}
		}
		if ok && time.Since(cached.at) < cacheAge {
			applyHubState(row, cached.state)
			continue
		}
		if activeState(row.State) || len(cached.state.QueuedPrompts) > 0 ||
			(row.State == StateFailed && row.FailureReason == "") {
			wants = append(wants, i)
		}
	}
	if len(wants) == 0 {
		return
	}
	sort.SliceStable(wants, func(a, b int) bool {
		return rows[wants[a]].LastActivity.After(rows[wants[b]].LastActivity)
	})
	const maxHubFetches = 8
	if len(wants) > maxHubFetches {
		offset := s.hubFetchCur % len(wants)
		rotated := append(append([]int{}, wants[offset:]...), wants[:offset]...)
		wants = rotated[:maxHubFetches]
		s.hubFetchCur++
	}
	type result struct {
		index int
		state cloud.HubState
		err   error
	}
	results := make(chan result, len(wants))
	for _, idx := range wants {
		idx := idx
		threadID := rows[idx].ThreadID
		go func() {
			callCtx, cancel := context.WithTimeout(ctx, 10*time.Second)
			defer cancel()
			state, err := s.hub.HubThreadState(callCtx, threadID)
			results <- result{index: idx, state: state, err: err}
		}()
	}
	for range wants {
		res := <-results
		if res.err != nil {
			continue
		}
		s.hubStates[rows[res.index].ThreadID] = cachedHubState{at: time.Now(), state: res.state}
		applyHubState(&rows[res.index], res.state)
	}
}

// applyHubState copies the hub's account of a thread onto a card row.
func applyHubState(row *Session, state cloud.HubState) {
	if state.RunID != "" {
		row.RunID = state.RunID
	}
	role := state.Role
	if role == "" && state.Thread != nil {
		role = state.Thread.Role
	}
	if role != "" {
		row.Access.Role = role
		row.Access.Permissions = nil
	}
	row.Live = state.Live
	row.Attached = state.Attached
	row.SteeringSupported = state.SteeringSupported
	row.Queued = nil
	for _, p := range state.QueuedPrompts {
		text := strings.TrimSpace(p.Text)
		if text != "" {
			row.Queued = append(row.Queued, text)
		}
	}
	if st := strings.ToLower(strings.TrimSpace(state.State)); st != "" && st != "unknown" {
		row.State = normalizeState(st)
	}
	row.FailureReason = strings.TrimSpace(state.FailureReason)
	if row.State == StateFailed && row.FailureReason != "" {
		row.Recent = failureReasonEvents(row.Recent, row.FailureReason)
	}
	if q := cloud.ParseHubQuestion(state.PendingQuestion); q != nil {
		row.HubQuestion = q
		row.Question = QuestionFromHub(q, row.ThreadID, row.RunID)
		row.State = StateWaiting
		row.LastActivity = newestTime(row.LastActivity, time.Now())
	} else if row.State != StateWaiting {
		row.HubQuestion = nil
		row.Question = nil
	}
}

// failureReasonEvents puts the plain failure reason first so every card
// view shows it and repeated refreshes do not add copies.
func failureReasonEvents(recent []Event, reason string) []Event {
	if len(recent) > 0 && recent[0].Kind == "failure" && recent[0].Text == reason {
		return recent
	}
	out := make([]Event, 0, len(recent)+1)
	out = append(out, Event{At: time.Now(), Kind: "failure", Role: "assistant", Text: reason})
	return append(out, recent...)
}

// QuestionFromHub turns a cloud question into the same question.Request a
// local card uses, so the same inline form answers both.
func QuestionFromHub(q *cloud.HubQuestion, threadID, runID string) *question.Request {
	if q == nil {
		return nil
	}
	batchID := q.ID
	if batchID == "" {
		batchID = "hub:" + threadID + ":" + runID
	}
	text := strings.TrimSpace(q.Prompt)
	if text == "" {
		switch {
		case strings.Contains(q.Method, "permission"):
			text = "Allow this action on the cloud machine?"
		case strings.Contains(q.Method, "elicitation"):
			text = "The cloud agent needs your input."
		default:
			text = "The cloud agent is waiting for your answer."
		}
	}
	desc := "This answer goes to the cloud agent on this thread."
	qq := question.Question{
		ID:          "answer",
		Text:        oneLine(text, question.MaxQuestionLength),
		Description: desc,
	}
	if q.ID != "" {
		qq.ID = q.ID
	}
	if len(q.Options) > 0 {
		qq.Type = question.TypeSingleChoice
		for i, opt := range q.Options {
			if i >= question.MaxChoices {
				break
			}
			id := firstNonEmpty(opt.ID, fmt.Sprintf("option-%d", i+1))
			label := firstNonEmpty(opt.Label, id)
			qq.Choices = append(qq.Choices, question.Choice{
				ID:          id,
				Label:       oneLine(label, question.MaxChoiceLabelLength),
				Description: oneLine(opt.Description, question.MaxChoiceDescriptionLength),
			})
		}
		if len(qq.Choices) < 2 {
			if len(qq.Choices) == 1 {
				qq.Type = question.TypeFreeText
				qq.Description = desc + " Option: " + qq.Choices[0].Label + " (" + qq.Choices[0].ID + ")"
				qq.Choices = nil
			}
		}
	} else {
		qq.Type = question.TypeFreeText
	}
	return &question.Request{
		ID:        batchID,
		SessionID: threadID,
		Questions: []question.Question{qq},
	}
}

// HubAnswerFor maps a form answer back to the hub's answer body.
func HubAnswerFor(q *cloud.HubQuestion, ans question.Answer) map[string]any {
	optionID := ""
	text := strings.TrimSpace(ans.FillInText)
	if len(ans.SelectedIDs) > 0 {
		optionID = ans.SelectedIDs[0]
	}
	if ans.Yes != nil && optionID == "" && text == "" {
		if *ans.Yes {
			text = "yes"
		} else {
			text = "no"
		}
	}
	if optionID == "" && q != nil {
		for _, opt := range q.Options {
			if text != "" && strings.EqualFold(opt.Label, text) {
				optionID = opt.ID
				text = ""
				break
			}
		}
	}
	action := "select"
	if optionID == "" && q != nil && len(q.Options) == 0 && q.Method != "" {
		if strings.Contains(strings.ToLower(q.Method), "elicitation") {
			action = "accept"
		}
	}
	return q.AnswerPayload(optionID, text, action)
}

func (s *Service) listThreads(ctx context.Context) ([]threads.Thread, string) {
	callCtx, cancel := context.WithTimeout(ctx, 20*time.Second)
	defer cancel()
	list, err := s.account.ListThreads(callCtx, "", "")
	if err != nil {
		return nil, err.Error()
	}
	return list, ""
}

func (s *Service) listRuns(ctx context.Context) ([]threads.Run, error) {
	var runs []threads.Run
	var err error
	for attempt := 1; attempt <= 2; attempt++ {
		callCtx, cancel := context.WithTimeout(ctx, 20*time.Second)
		runs, err = s.account.ListRuns(callCtx, "", "")
		cancel()
		if err == nil {
			break
		}
		if !sleepCtx(ctx, time.Second) {
			break
		}
	}
	if err != nil {
		return nil, err
	}
	return runs, nil
}

// groupRuns buckets runs by thread with the newest run first.
func groupRuns(runs []threads.Run) map[string][]threads.Run {
	byThread := make(map[string][]threads.Run, len(runs))
	for _, run := range runs {
		byThread[run.ThreadID] = append(byThread[run.ThreadID], run)
	}
	for id := range byThread {
		byThread[id] = sortedRuns(byThread[id])
	}
	return byThread
}

// refreshEvents fills the cache for threads whose events are stale. It
// fetches active threads first, then a bounded number of idle ones, so a
// refresh never turns into one request per thread.
func (s *Service) refreshEvents(ctx context.Context, accountThreads []threads.Thread, runsByThread map[string][]threads.Run) {
	var wants []eventWant
	for _, thread := range accountThreads {
		if isInternalThread(thread.Title) {
			continue
		}
		active := activeState(threadState(thread, runsByThread[thread.ID]))
		s.eventsMu.Lock()
		cached, ok := s.events[thread.ID]
		s.eventsMu.Unlock()
		age := idleEventsAge
		if active {
			age = activeEventsAge
		}
		if ok && time.Since(cached.at) < age {
			continue
		}
		wants = append(wants, eventWant{id: thread.ID, active: active})
	}
	sort.SliceStable(wants, func(i, j int) bool { return wants[i].active && !wants[j].active })
	if len(wants) > maxEventsFetches {
		active := 0
		for active < len(wants) && wants[active].active {
			active++
		}
		if active < len(wants) {
			rest := wants[active:]
			offset := s.fetchCursor % len(rest)
			rotated := append(append([]eventWant{}, rest[offset:]...), rest[:offset]...)
			wants = append(wants[:active:active], rotated...)
		}
		s.fetchCursor++
		wants = wants[:maxEventsFetches]
	}
	for _, w := range wants {
		w := w
		go s.fetchEvents(w.id)
	}
}

// fetchEvents reads one thread's transcript in the background and keeps
// it for the next rows. The screen never waits on it, so run states stay
// live even when the account is slow.
func (s *Service) fetchEvents(threadID string) {
	eventSlots <- struct{}{}
	defer func() { <-eventSlots }()
	s.eventsMu.Lock()
	if s.inFlight[threadID] {
		s.eventsMu.Unlock()
		return
	}
	s.inFlight[threadID] = true
	s.eventsMu.Unlock()
	defer func() {
		s.eventsMu.Lock()
		delete(s.inFlight, threadID)
		s.eventsMu.Unlock()
	}()
	ctx, cancel := context.WithTimeout(context.Background(), 25*time.Second)
	defer cancel()
	snapshot, err := s.account.GetThread(ctx, threadID, recentEvents)
	if err != nil {
		return
	}
	s.eventsMu.Lock()
	s.events[threadID] = cachedEvents{at: time.Now(), events: snapshot.Events, run: snapshot.Runs}
	s.eventsMu.Unlock()
}

func (s *Service) sessionFromThread(thread threads.Thread, runs []threads.Run) Session {
	row := Session{
		ID:       thread.ID,
		ThreadID: thread.ID,
		Title:    firstNonEmpty(thread.Title, "Untitled Session"),
		Project:  thread.ProjectKey,
		Source:   thread.Source,
		State:    threadState(thread, runs),
		Access: threads.Access{
			Role:        thread.Role,
			Permissions: thread.Permissions,
			Team:        thread.TeamName,
			Visibility:  thread.Visibility,
		},
	}
	if len(runs) > 0 {
		latest := runs[0]
		row.RunID = latest.ID
		row.Machine = latest.Machine
		row.Model = latest.Model
		row.StartedAt = parseTime(latest.StartedAt)
		row.EndedAt = parseTime(latest.EndedAt)
		row.LastActivity = parseTime(firstNonEmpty(latest.EndedAt, latest.StartedAt))
	}
	row.LastActivity = newestTime(row.LastActivity, parseTime(thread.LastEventAt), parseTime(thread.UpdatedAt))
	if row.Machine == "" {
		row.Machine = row.Source
	}
	row.Prompt, row.Recent, row.Helpers = s.readEvents(thread.ID)
	return row
}

// readEvents turns a thread snapshot into the prompt line, the newest
// readable events and the newest state of each helper.
func (s *Service) readEvents(threadID string) (string, []Event, []Helper) {
	s.eventsMu.Lock()
	cached, ok := s.events[threadID]
	s.eventsMu.Unlock()
	if !ok {
		return "", nil, nil
	}
	type payload struct {
		Role   string `json:"role"`
		Parts  []part `json:"parts"`
		Helper string `json:"helper_id"`
		Name   string `json:"name"`
		State  string `json:"state"`
	}
	prompt := ""
	helpers := map[string]*Helper{}
	var order []string
	for _, event := range cached.events {
		var p payload
		if err := json.Unmarshal(event.Payload, &p); err != nil {
			continue
		}
		at := parseTime(event.CreatedAt)
		if event.Kind == threads.EventKindHelper {
			if p.Helper == "" {
				continue
			}
			h := helpers[p.Helper]
			if h == nil {
				h = &Helper{ID: p.Helper, Name: firstNonEmpty(p.Name, shortID(p.Helper))}
				helpers[p.Helper] = h
				order = append(order, p.Helper)
			}
			h.State = normalizeState(p.State)
			h.LastAt = at
			continue
		}
		if prompt == "" && p.Role == stringRoleUser && event.Kind == threads.EventKindMessage {
			prompt = oneLine(partsText(p.Parts), 140)
		}
	}
	recent := make([]Event, 0, 30)
	for i := len(cached.events) - 1; i >= 0 && len(recent) < 30; i-- {
		event := cached.events[i]
		var p payload
		if err := json.Unmarshal(event.Payload, &p); err != nil {
			continue
		}
		if event.Kind == threads.EventKindHelper {
			recent = append(recent, Event{
				At: parseTime(event.CreatedAt), Kind: "helper",
				Text: firstNonEmpty(p.Name, "helper") + " " + string(normalizeState(p.State)),
			})
			continue
		}
		text := oneLine(partsText(p.Parts), 200)
		if text == "" {
			continue
		}
		recent = append(recent, Event{At: parseTime(event.CreatedAt), Kind: event.Kind, Role: p.Role, Text: text})
	}
	helperList := make([]Helper, 0, len(order))
	for _, id := range order {
		helperList = append(helperList, *helpers[id])
	}
	return prompt, recent, helperList
}

// sessionFromLocal describes a session the account does not know.
func (s *Service) sessionFromLocal(sess session.Session, all []session.Session) Session {
	state := StateDone
	if s.local != nil && s.local.Busy(sess.ID) {
		state = StateRunning
	}
	row := Session{
		ID:             sess.ID,
		LocalSessionID: sess.ID,
		Title:          firstNonEmpty(sess.Title, "Untitled Session"),
		Source:         "local",
		Machine:        s.machine,
		State:          state,
		StartedAt:      time.Unix(sess.CreatedAt, 0),
		LastActivity:   time.Unix(sess.UpdatedAt, 0),
	}
	for _, child := range all {
		if child.ParentSessionID != sess.ID {
			continue
		}
		row.Helpers = append(row.Helpers, Helper{
			ID:     child.ID,
			Name:   firstNonEmpty(child.Title, shortID(child.ID)),
			State:  helperLocalState(child, s.local),
			LastAt: time.Unix(child.UpdatedAt, 0),
		})
	}
	return row
}

func helperLocalState(child session.Session, local Local) State {
	if local != nil && local.Busy(child.ID) {
		return StateRunning
	}
	return StateDone
}

// readCursors maps a local session id to its account thread id.
func (s *Service) readCursors() map[string]string {
	out := map[string]string{}
	if s.cursors == "" {
		return out
	}
	entries, err := os.ReadDir(s.cursors)
	if err != nil {
		return out
	}
	for _, entry := range entries {
		if entry.IsDir() || !strings.HasSuffix(entry.Name(), ".json") {
			continue
		}
		data, err := os.ReadFile(filepath.Join(s.cursors, entry.Name()))
		if err != nil {
			continue
		}
		var cursor struct {
			ThreadID string `json:"thread_id"`
		}
		if err := json.Unmarshal(data, &cursor); err != nil || cursor.ThreadID == "" {
			continue
		}
		out[strings.TrimSuffix(entry.Name(), ".json")] = cursor.ThreadID
	}
	return out
}

func threadState(thread threads.Thread, runs []threads.Run) State {
	if len(runs) > 0 {
		return normalizeState(runs[0].State)
	}
	return normalizeState(thread.State)
}

// StateFor maps an API state name to the screen's state.
func StateFor(state string) State { return normalizeState(state) }

func normalizeState(state string) State {
	switch strings.ToLower(strings.TrimSpace(state)) {
	case string(StateRunning):
		return StateRunning
	case string(StateWaiting):
		return StateWaiting
	case string(StateDone):
		return StateDone
	case string(StateFailed):
		return StateFailed
	case string(StateStopped):
		return StateStopped
	case "created", "active", "pending":
		return StateStarting
	}
	return StateDone
}

func activeState(state State) bool {
	return state == StateRunning || state == StateWaiting || state == StateStarting
}

func sortedRuns(runs []threads.Run) []threads.Run {
	sort.SliceStable(runs, func(i, j int) bool {
		return parseTime(runs[i].StartedAt).After(parseTime(runs[j].StartedAt))
	})
	return runs
}

func sortSessions(sessions []Session) {
	rank := func(s Session) int {
		switch s.State {
		case StateWaiting:
			return 0
		case StateRunning:
			return 1
		case StateStarting:
			return 2
		case StateFailed:
			return 3
		case StateDone:
			return 4
		}
		return 5
	}
	sort.SliceStable(sessions, func(i, j int) bool {
		if a, b := rank(sessions[i]), rank(sessions[j]); a != b {
			return a < b
		}
		return sessions[i].LastActivity.After(sessions[j].LastActivity)
	})
}

func parseTime(value string) time.Time {
	if value == "" {
		return time.Time{}
	}
	for _, layout := range []string{time.RFC3339Nano, time.RFC3339} {
		if t, err := time.Parse(layout, value); err == nil {
			return t
		}
	}
	return time.Time{}
}

func newestTime(times ...time.Time) time.Time {
	var out time.Time
	for _, t := range times {
		if t.After(out) {
			out = t
		}
	}
	return out
}

func isInternalThread(title string) bool {
	return strings.HasPrefix(strings.TrimSpace(title), "title-")
}

func isInternalSession(id string) bool {
	return strings.HasPrefix(id, "title-")
}

func firstNonEmpty(values ...string) string {
	for _, value := range values {
		if strings.TrimSpace(value) != "" {
			return value
		}
	}
	return ""
}

func shortID(id string) string {
	if len(id) > 8 {
		return id[:8]
	}
	return id
}

func oneLine(text string, limit int) string {
	text = strings.Join(strings.Fields(text), " ")
	if limit > 0 && len(text) > limit {
		text = strings.TrimSpace(text[:limit]) + "…"
	}
	return text
}

func partsText(parts []part) string {
	var sb strings.Builder
	for _, p := range parts {
		if p.Text == "" {
			continue
		}
		if sb.Len() > 0 {
			sb.WriteString(" ")
		}
		sb.WriteString(p.Text)
	}
	return sb.String()
}

type part struct {
	Type string `json:"type"`
	Text string `json:"text"`
}

// stringRoleUser is message.Role("user") kept as a plain string so this
// package does not depend on the message model.
const stringRoleUser = "user"
