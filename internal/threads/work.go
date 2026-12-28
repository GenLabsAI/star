package threads

// Cloud work is the account's record of cloud turns (GenLabsAI/star#42).
//
// A cloud turn belongs to the cloud: the bridge records it in its thread
// with the run token Star mints, whether or not a client is watching.
// This file reads that record back:
//
//   - CloudWork lists the cloud runs the account holds, with the state
//     and the time each last did something, so a reopened app can show
//     work that ran while it was closed.
//   - ImportThread rebuilds a turn into a local session from the
//     append-only event log, so the normal chat renders its steps. It
//     only imports events past the cursor this machine already applied
//     and skips a message the local store already holds, so reading the
//     record twice never duplicates the transcript.
//
// The record is the truth. The laptop holds a copy, never the only copy.

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"

	"github.com/charmbracelet/crush/internal/cloud"
	"github.com/charmbracelet/crush/internal/message"
)

// Work is one cloud run as a list shows it: what it was, its state, and
// when it last did something. TeamName marks a session that belongs to a
// team, and is empty for the account's own sessions.
type Work struct {
	ThreadID        string
	RunID           string
	Title           string
	TeamName        string
	Visibility      string
	State           string
	Model           string
	Machine         string
	StartedAt       string
	EndedAt         string
	LastActivity    string
	LastHeartbeatAt string
	LeaseExpiresAt  string
	LeaseSeconds    int
	DeviceID        string
	Local           bool
}

// Active reports whether the run has not reached a terminal state, so a
// reader expects more to arrive.
func (w Work) Active() bool {
	switch w.State {
	case RunCreated, RunRunning, RunWaiting:
		return true
	}
	return false
}

// LastActiveTime is the best timestamp the record has for the run: the
// thread's last event, then the run's end, then its start. A zero time
// means the record carried none.
func (w Work) LastActiveTime() time.Time {
	for _, value := range []string{w.LastActivity, w.EndedAt, w.StartedAt} {
		if t, ok := parseRecordTime(value); ok {
			return t
		}
	}
	return time.Time{}
}

// StateLabel is the word a list shows for the run's state.
func (w Work) StateLabel() string {
	switch w.State {
	case RunRunning:
		return "running"
	case RunWaiting:
		return "waiting on you"
	case RunDone:
		return "finished"
	case RunFailed:
		return "failed"
	case RunStopped:
		return "stopped"
	case RunCreated:
		return "starting"
	case "active", "open":
		return "open"
	}
	if w.State == "" {
		return "unknown"
	}
	return w.State
}

// parseRecordTime accepts the shapes the API uses: RFC 3339 with an
// offset, and the same without one.
func parseRecordTime(value string) (time.Time, bool) {
	value = strings.TrimSpace(value)
	if value == "" {
		return time.Time{}, false
	}
	for _, layout := range []string{time.RFC3339Nano, time.RFC3339, "2006-01-02T15:04:05.999999"} {
		if t, err := time.Parse(layout, value); err == nil {
			return t, true
		}
	}
	return time.Time{}, false
}

// CloudWork lists the cloud runs in this project's account threads, with
// their state and last activity, newest activity first. It is data for a
// list screen; nothing here changes a run.
func (r *Recorder) CloudWork(ctx context.Context) ([]Work, error) {
	client, ok := r.accountClient()
	if !ok {
		return nil, nil
	}
	// The backend sweep runs on the reads below for runs that carry lease
	// fields. SweepStaleRuns only patches runs from a backend that does not
	// return those fields, so a dead run does not stay running there.
	if _, serr := SweepStaleRuns(ctx, client, r.ProjectKey(), DefaultLeaseTTL, time.Now()); serr != nil {
		slog.Warn("Failed to sweep stale cloud runs", "error", serr)
	}
	accountThreads, err := client.ListThreads(ctx, r.ProjectKey(), "")
	if err != nil {
		return nil, fmt.Errorf("Failed to list your cloud work: %w", err)
	}
	cloud := make(map[string]Thread, len(accountThreads))
	for _, thread := range accountThreads {
		if thread.Source == "cloud" {
			cloud[thread.ID] = thread
		}
	}
	if len(cloud) == 0 {
		return nil, nil
	}
	runs, err := client.ListRuns(ctx, "", "")
	if err != nil {
		return nil, fmt.Errorf("Failed to list your cloud runs: %w", err)
	}
	work := make([]Work, 0, len(runs))
	for _, run := range runs {
		thread, ok := cloud[run.ThreadID]
		if !ok {
			continue
		}
		work = append(work, Work{
			ThreadID:        run.ThreadID,
			RunID:           run.ID,
			Title:           thread.Title,
			Visibility:      thread.Visibility,
			State:           run.State,
			Model:           run.Model,
			Machine:         run.Machine,
			StartedAt:       run.StartedAt,
			EndedAt:         run.EndedAt,
			LastActivity:    thread.LastEventAt,
			LastHeartbeatAt: run.LastHeartbeatAt,
			LeaseExpiresAt:  run.LeaseExpiresAt,
			LeaseSeconds:    run.LeaseSeconds,
			DeviceID:        run.DeviceID,
			Local:           run.Local,
		})
	}
	// Team sessions appear beside the account's own sessions, marked
	// with the team name. Team routes that are not deployed or refuse
	// access leave the account's own work untouched.
	if teams, terr := client.Teams(ctx); terr == nil {
		byThread := make(map[string]int, len(work))
		for i := range work {
			byThread[work[i].ThreadID] = i
		}
		for _, team := range teams {
			teamThreads, terr := client.TeamThreads(ctx, team.ID)
			if terr != nil {
				continue
			}
			for _, thread := range teamThreads {
				if at, ok := byThread[thread.ID]; ok {
					if work[at].TeamName == "" {
						work[at].TeamName = team.Name
					}
					if work[at].Visibility == "" {
						work[at].Visibility = thread.Visibility
					}
					continue
				}
				byThread[thread.ID] = len(work)
				work = append(work, Work{
					ThreadID:     thread.ID,
					Title:        thread.Title,
					TeamName:     team.Name,
					Visibility:   thread.Visibility,
					State:        thread.State,
					StartedAt:    thread.CreatedAt,
					LastActivity: thread.LastEventAt,
				})
			}
		}
	}
	sort.SliceStable(work, func(i, j int) bool {
		return work[i].LastActiveTime().After(work[j].LastActiveTime())
	})
	return work, nil
}

// AccountThreads lists every thread the signed-in account holds: the
// account's own threads (cloud and local), threads shared directly with
// it, and the team threads it may see. Each thread appears once with
// its account section filled in. A thread is an own thread when the
// account says the caller owns it, a team thread when a team route
// returned it and the caller does not own it, and shared with the
// caller otherwise. A local thread from another device joins this list
// so every client sees the same account session list. Team routes that
// are not deployed or refuse access leave the account's own threads
// untouched.
func (r *Recorder) AccountThreads(ctx context.Context) ([]Thread, error) {
	client, ok := r.accountClient()
	if !ok || client == nil {
		return nil, nil
	}
	own, err := client.ListThreads(ctx, "", "")
	if err != nil {
		return nil, err
	}

	type teamMeta struct {
		teamID      string
		teamName    string
		visibility  string
		role        string
		permissions PermissionList
	}
	meta := make(map[string]teamMeta)
	teamOrder := make([]Thread, 0)
	if teams, terr := client.Teams(ctx); terr == nil {
		for _, team := range teams {
			items, ierr := client.TeamThreads(ctx, team.ID)
			if ierr != nil {
				continue
			}
			for _, thread := range items {
				teamName := strings.TrimSpace(thread.TeamName)
				if teamName == "" {
					teamName = team.Name
				}
				teamID := strings.TrimSpace(thread.TeamID)
				if teamID == "" {
					teamID = team.ID
				}
				visibility := strings.TrimSpace(thread.Visibility)
				if visibility == "" {
					visibility = "public"
				}
				_, exists := meta[thread.ID]
				current := meta[thread.ID]
				if current.teamName == "" {
					current.teamName = teamName
				}
				if current.teamID == "" {
					current.teamID = teamID
				}
				if current.visibility == "" {
					current.visibility = visibility
				}
				if current.role == "" {
					current.role = strings.TrimSpace(thread.Role)
				}
				if len(current.permissions) == 0 {
					current.permissions = thread.Permissions
				}
				meta[thread.ID] = current
				if !exists {
					teamOrder = append(teamOrder, thread)
				}
			}
		}
	}

	result := make([]Thread, 0, len(own)+len(teamOrder))
	index := make(map[string]int, len(own)+len(teamOrder))
	add := func(thread Thread) {
		if at, seen := index[thread.ID]; seen {
			existing := &result[at]
			if existing.TeamName == "" {
				existing.TeamName = thread.TeamName
			}
			if existing.TeamID == "" {
				existing.TeamID = thread.TeamID
			}
			if existing.Visibility == "" {
				existing.Visibility = thread.Visibility
			}
			if existing.Role == "" {
				existing.Role = thread.Role
			}
			if len(existing.Permissions) == 0 {
				existing.Permissions = thread.Permissions
			}
			if existing.AccountSection == "" {
				existing.AccountSection = thread.AccountSection
			}
			return
		}
		index[thread.ID] = len(result)
		result = append(result, thread)
	}
	applyMeta := func(thread *Thread, inTeam bool) {
		if !inTeam {
			return
		}
		m := meta[thread.ID]
		if strings.TrimSpace(thread.TeamName) == "" {
			thread.TeamName = m.teamName
		}
		if strings.TrimSpace(thread.TeamID) == "" {
			thread.TeamID = m.teamID
		}
		if strings.TrimSpace(thread.Visibility) == "" {
			thread.Visibility = m.visibility
		}
		if strings.TrimSpace(thread.Role) == "" {
			thread.Role = m.role
		}
		if len(thread.Permissions) == 0 && len(m.permissions) > 0 {
			thread.Permissions = m.permissions
		}
	}
	for _, thread := range own {
		_, inTeam := meta[thread.ID]
		applyMeta(&thread, inTeam)
		if strings.EqualFold(strings.TrimSpace(thread.Role), RoleOwner) {
			thread.AccountSection = "yours"
		} else if inTeam {
			thread.AccountSection = "team"
		} else {
			thread.AccountSection = "shared"
		}
		add(thread)
	}
	for _, thread := range teamOrder {
		if _, seen := index[thread.ID]; seen {
			continue
		}
		applyMeta(&thread, true)
		thread.AccountSection = "team"
		add(thread)
	}
	return result, nil
}

// LastSequenceFor returns the newest account sequence this machine has
// already applied for a session. A resume asks the cloud for everything
// after it, so no step is streamed twice.
func (r *Recorder) LastSequenceFor(sessionID string) int64 {
	st := r.state(sessionID)
	st.mu.Lock()
	defer st.mu.Unlock()
	if st.threadID == "" {
		if stored, ok := r.readIndex(sessionID); ok {
			return stored.LastSequence
		}
	}
	return st.lastSeq
}

// ActiveRun returns the newest run in a thread when it has not reached a
// terminal state, so a reader knows the cloud may still be holding the
// turn open. It reads the account, not the local copy.
func (r *Recorder) ActiveRun(ctx context.Context, threadID string) (Work, bool, error) {
	client, ok := r.accountClient()
	if !ok || threadID == "" {
		return Work{}, false, nil
	}
	snapshot, err := client.GetThread(ctx, threadID, 0)
	if err != nil {
		return Work{}, false, err
	}
	var newest *Run
	for i := range snapshot.Runs {
		run := &snapshot.Runs[i]
		if newest == nil || run.StartedAt > newest.StartedAt {
			newest = run
		}
	}
	if newest == nil {
		return Work{}, false, nil
	}
	work := Work{
		ThreadID:        threadID,
		RunID:           newest.ID,
		Title:           snapshot.Thread.Title,
		State:           newest.State,
		Model:           newest.Model,
		Machine:         newest.Machine,
		StartedAt:       newest.StartedAt,
		EndedAt:         newest.EndedAt,
		LastActivity:    snapshot.Thread.LastEventAt,
		LastHeartbeatAt: newest.LastHeartbeatAt,
		LeaseExpiresAt:  newest.LeaseExpiresAt,
		LeaseSeconds:    newest.LeaseSeconds,
		DeviceID:        newest.DeviceID,
		Local:           newest.Local,
	}
	return work, work.Active(), nil
}

// ThreadIDFor returns the account thread a local session already points
// at, from the cursor file. Empty when the session has none.
func (r *Recorder) ThreadIDFor(sessionID string) string {
	if stored, ok := r.readIndex(sessionID); ok {
		return stored.ThreadID
	}
	return ""
}

// SessionForThread finds the local session that points at an account
// thread, by reading the cursor files this machine wrote. Empty when no
// local session knows the thread.
func (r *Recorder) SessionForThread(threadID string) string {
	if threadID == "" || r.dataDir == "" {
		return ""
	}
	dir := filepath.Join(r.dataDir, indexDirName)
	entries, err := os.ReadDir(dir)
	if err != nil {
		return ""
	}
	for _, entry := range entries {
		if entry.IsDir() || !strings.HasSuffix(entry.Name(), ".json") {
			continue
		}
		data, err := os.ReadFile(filepath.Join(dir, entry.Name()))
		if err != nil {
			continue
		}
		var stored index
		if err := json.Unmarshal(data, &stored); err != nil {
			continue
		}
		if stored.ThreadID == threadID {
			return strings.TrimSuffix(entry.Name(), ".json")
		}
	}
	return ""
}

// BindThread points a local session at an existing account thread, so the
// next reload of that session reads and writes the same record.
func (r *Recorder) BindThread(sessionID, threadID, source string) error {
	if sessionID == "" || threadID == "" {
		return errors.New("a session and a thread are both needed")
	}
	if source == "" {
		source = "cloud"
	}
	st := r.state(sessionID)
	st.mu.Lock()
	st.threadID = threadID
	st.source = source
	st.mu.Unlock()
	return r.writeIndex(sessionID, index{
		ThreadID:   threadID,
		ProjectKey: r.ProjectKey(),
		Source:     source,
	})
}

// MessageStore is the part of the message store an import needs. It is
// kept small so a test can stand in for it.
type MessageStore interface {
	List(ctx context.Context, sessionID string) ([]message.Message, error)
	Create(ctx context.Context, sessionID string, params message.CreateMessageParams) (message.Message, error)
}

// ImportThread reads one account thread and writes the messages this
// local session does not have yet, in sequence order. It returns how many
// messages were added. The messages go straight into the given store, not
// through the account recorder, so reading the record never appends to
// it again.
func (r *Recorder) ImportThread(ctx context.Context, msgs MessageStore, sessionID, threadID string) (int, error) {
	if msgs == nil {
		return 0, errors.New("a message store is needed to read a cloud turn")
	}
	client, ok := r.accountClient()
	if !ok {
		return 0, errors.New("Cloud work needs a sign-in: run `star login`, or set DECA_API_KEY")
	}
	if threadID == "" {
		return 0, nil
	}
	snapshot, err := client.GetThread(ctx, threadID, transcriptWindow)
	if err != nil {
		return 0, fmt.Errorf("Failed to read the cloud turn: %w", err)
	}

	stored, _ := r.readIndex(sessionID)
	existing, err := msgs.List(ctx, sessionID)
	if err != nil {
		return 0, fmt.Errorf("Failed to read the local transcript: %w", err)
	}
	seen := make(map[string]bool, len(existing))
	for _, msg := range existing {
		seen[signature(string(msg.Role), partsOf(msg))] = true
	}

	// The event log appends a message more than once as it streams, so
	// keep the newest payload per message id and the order it first
	// appeared in.
	order := make([]string, 0, len(snapshot.Events))
	newest := make(map[string]map[string]any, len(snapshot.Events))
	for _, event := range snapshot.Events {
		if event.Sequence <= stored.LastSequence || event.Kind != EventKindMessage {
			continue
		}
		var payload map[string]any
		if err := json.Unmarshal(event.Payload, &payload); err != nil {
			continue
		}
		id, _ := payload["message_id"].(string)
		if id == "" {
			continue
		}
		if _, seenBefore := newest[id]; !seenBefore {
			order = append(order, id)
		}
		// The payload normally carries when the message was made. An older
		// payload without it still gets the event's own timestamp.
		if _, ok := payload["created_at"].(string); !ok && event.CreatedAt != "" {
			payload["created_at"] = event.CreatedAt
		}
		newest[id] = payload
	}

	// A restored turn keeps its real step durations: the record's times
	// are shifted onto this machine's clock by the gap between when the
	// prompt was written up there and when it is read here.
	var shift int64
	var sawUser, haveShift bool
	imported := 0
	for _, id := range order {
		payload := newest[id]
		role, _ := payload["role"].(string)
		parts := partsFromPayload(payload["parts"])
		if len(parts) == 0 {
			continue
		}
		if role == string(message.User) {
			// The server's detached recorder stores the full wire prompt
			// (brief, preview note, memory, request) as the user message.
			// Show only what the user typed, which also matches the local
			// copy of a turn this app already has.
			for i, part := range parts {
				if text, ok := part.(message.TextContent); ok {
					parts[i] = message.TextContent{Text: cloud.UserPromptFromWire(text.Text)}
				}
			}
		}
		if role == string(message.Assistant) {
			// Raw cloud-machine errors are stored as assistant text. Show
			// the plain sentence instead of a stack of HTTP detail.
			for i, part := range parts {
				if text, ok := part.(message.TextContent); ok {
					parts[i] = message.TextContent{Text: cloud.NormalizeAgentText(text.Text)}
				}
			}
		}
		sig := signature(role, parts)
		if seen[sig] {
			continue
		}
		// A turn restored from the record has already happened, so its
		// steps are closed. Assistant messages get the finish part a
		// completed step carries, timed from the record, so the chat shows
		// when the step happened; other roles get one from Create.
		if role == string(message.Assistant) {
			// Stamp the step at its recorded time, moved onto this
			// machine's clock. With no prompt to anchor the shift, the step
			// is stamped when it was read, never with an impossible
			// duration.
			finishTime := time.Now().Unix()
			if created, _ := payload["created_at"].(string); sawUser && haveShift {
				if at, ok := parseRecordTime(created); ok {
					finishTime = at.Unix() + shift
				}
			}
			parts = append(parts, message.Finish{Reason: message.FinishReasonEndTurn, Time: finishTime})
		}
		model, _ := payload["model"].(string)
		if strings.TrimSpace(model) == "" {
			model, _ = payload["model_name"].(string)
		}
		if strings.TrimSpace(model) == "" && role == string(message.Assistant) {
			// Older records leave the message model empty; the run record
			// still names the model that served the turn.
			createdAt, _ := payload["created_at"].(string)
			model = threadRunModel(snapshot.Runs, createdAt)
		}
		provider, _ := payload["provider"].(string)
		stored, err := msgs.Create(ctx, sessionID, message.CreateMessageParams{
			Role:     message.MessageRole(role),
			Parts:    parts,
			Model:    model,
			Provider: provider,
		})
		if err != nil {
			return imported, fmt.Errorf("Failed to write the cloud turn: %w", err)
		}
		if role == string(message.User) {
			sawUser = true
			if !haveShift && stored.CreatedAt > 0 {
				if created, _ := payload["created_at"].(string); created != "" {
					if at, ok := parseRecordTime(created); ok {
						shift = stored.CreatedAt - at.Unix()
						haveShift = true
					}
				}
			}
		}

		seen[sig] = true
		imported++
	}

	// The reader is now at the record's newest sequence, so reopening
	// imports only what arrives next.
	st := r.state(sessionID)
	st.mu.Lock()
	st.threadID = threadID
	if snapshot.LastSequence > st.lastSeq {
		st.lastSeq = snapshot.LastSequence
		_ = r.writeIndex(sessionID, index{
			ThreadID:     threadID,
			ProjectKey:   r.ProjectKey(),
			Source:       st.source,
			LastSequence: st.lastSeq,
		})
	}
	st.mu.Unlock()
	return imported, nil
}

// threadRunModel picks the model name an imported assistant step should
// show when its own payload has none. It prefers a run that covers the
// step's time, then the newest run that names a model.
func threadRunModel(runs []Run, createdAt string) string {
	at, hasAt := parseRecordTime(createdAt)
	newestModel := ""
	var newestStart time.Time
	bestModel := ""
	var bestStart time.Time
	for _, run := range runs {
		model := strings.TrimSpace(run.Model)
		if model == "" {
			continue
		}
		start, hasStart := parseRecordTime(run.StartedAt)
		end, hasEnd := parseRecordTime(run.EndedAt)
		if hasAt && hasStart && !at.Before(start) && (!hasEnd || !at.After(end)) {
			return model
		}
		if hasStart && (bestModel == "" || start.After(bestStart)) && (!hasAt || !start.After(at)) {
			bestModel, bestStart = model, start
		}
		if newestModel == "" || (hasStart && start.After(newestStart)) {
			newestModel, newestStart = model, start
		}
	}
	if bestModel != "" {
		return bestModel
	}
	return newestModel
}

// signature is what "the same message" means for an import: its role and
// the shape of its parts. Two different states of one message never share
// it, and the same text restored twice always does.
func signature(role string, parts []message.ContentPart) string {
	var sb strings.Builder
	sb.WriteString(role)
	for _, part := range parts {
		sb.WriteString("\x00")
		switch p := part.(type) {
		case message.TextContent:
			sb.WriteString("text:" + p.Text)
		case message.ReasoningContent:
			sb.WriteString("reasoning:" + p.Thinking)
		case message.ToolCall:
			sb.WriteString("call:" + p.ID + ":" + p.Name + ":" + p.Input)
		case message.ToolResult:
			sb.WriteString("result:" + p.ToolCallID + ":" + p.Content)
		case message.ShellCommand:
			sb.WriteString("shell:" + p.Command + ":" + p.Output)
		case message.SubAgentReport:
			sb.WriteString("report:" + p.Label + ":" + p.Output)
		}
	}
	return sb.String()
}

// partsOf lists the parts of a stored message that describe a transcript
// step. Finish parts carry no content, so they are left out.
func partsOf(msg message.Message) []message.ContentPart {
	parts := make([]message.ContentPart, 0, len(msg.Parts))
	for _, part := range msg.Parts {
		if _, ok := part.(message.Finish); ok {
			continue
		}
		parts = append(parts, part)
	}
	return parts
}

// partsFromPayload rebuilds content parts from the event payload's parts.
func partsFromPayload(raw any) []message.ContentPart {
	items, ok := raw.([]any)
	if !ok {
		return nil
	}
	parts := make([]message.ContentPart, 0, len(items))
	for _, item := range items {
		part, ok := item.(map[string]any)
		if !ok {
			continue
		}
		kind, _ := part["type"].(string)
		switch kind {
		case "text":
			text, _ := part["text"].(string)
			if text != "" {
				parts = append(parts, message.TextContent{Text: text})
			}
		case "reasoning":
			text, _ := part["text"].(string)
			if text != "" {
				parts = append(parts, message.ReasoningContent{Thinking: text})
			}
		case "tool_call":
			id, _ := part["id"].(string)
			name, _ := part["name"].(string)
			input, _ := part["input"].(string)
			parts = append(parts, message.ToolCall{ID: id, Name: name, Input: input, Finished: true})
		case "tool_result":
			id, _ := part["tool_call_id"].(string)
			name, _ := part["name"].(string)
			content, _ := part["content"].(string)
			isError, _ := part["is_error"].(bool)
			parts = append(parts, message.ToolResult{ToolCallID: id, Name: name, Content: content, IsError: isError})
		case "shell_command":
			command, _ := part["command"].(string)
			output, _ := part["output"].(string)
			exitCode := 0
			if raw, ok := part["exit_code"].(float64); ok {
				exitCode = int(raw)
			}
			parts = append(parts, message.ShellCommand{Command: command, Output: output, ExitCode: exitCode})
		case "subagent_report":
			label, _ := part["label"].(string)
			output, _ := part["output"].(string)
			failed, _ := part["failed"].(bool)
			parts = append(parts, message.SubAgentReport{Label: label, Output: output, Failed: failed})
		}
	}
	return parts
}
