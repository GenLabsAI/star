package workspace

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"os"
	"strings"
	"sync"
	"time"

	"github.com/charmbracelet/crush/internal/cloud"
	"github.com/charmbracelet/crush/internal/question"
)

// cloudQuestionPollInterval is how often an open cloud thread checks the
// account's question route. The route rebuilds the pending question from
// the thread's saved events, so the same check works after a reload.
var cloudQuestionPollInterval = 500 * time.Millisecond

// cloudQuestionWatch tracks one local session that is showing a cloud
// thread and watching for a pending question.
type cloudQuestionWatch struct {
	sessionID string
	threadID  string
	cancel    context.CancelFunc

	mu    sync.Mutex
	runID string
	// followThread is true for a watcher opened with the thread (no run
	// id yet): it keeps polling after a finished run so a later prompt on
	// the same open thread can still ask a question.
	followThread bool
	batchID      string
	handledID    string
	// hubCleared marks batches the watcher already cleared because the
	// hub reported no pending question or a stopped run. An Ask call
	// that returns ErrCancelled for one of these must not send a cancel
	// answer back to the hub.
	hubCleared map[string]bool
}

func (w *cloudQuestionWatch) currentRunID() string {
	w.mu.Lock()
	defer w.mu.Unlock()
	return w.runID
}

func (w *cloudQuestionWatch) followsThread() bool {
	w.mu.Lock()
	defer w.mu.Unlock()
	return w.followThread
}

func (w *cloudQuestionWatch) setRunID(runID string) {
	if runID == "" {
		return
	}
	w.mu.Lock()
	w.runID = runID
	w.mu.Unlock()
}

func (w *cloudQuestionWatch) markHubCleared(batchID string) {
	if batchID == "" {
		return
	}
	w.mu.Lock()
	if w.hubCleared == nil {
		w.hubCleared = make(map[string]bool)
	}
	w.hubCleared[batchID] = true
	w.batchID = ""
	if w.handledID == batchID {
		w.handledID = ""
	}
	w.mu.Unlock()
}

func (w *cloudQuestionWatch) consumeHubCleared(batchID string) bool {
	w.mu.Lock()
	defer w.mu.Unlock()
	if w.hubCleared[batchID] {
		delete(w.hubCleared, batchID)
		return true
	}
	return false
}

// startCloudQuestionWatch starts, or keeps, the watcher for one local
// session showing one cloud thread. It returns the watch so the caller
// that started a run can stop it when that run ends.
func (w *AppWorkspace) startCloudQuestionWatch(sessionID, threadID, runID string) *cloudQuestionWatch {
	if w == nil || w.app == nil || w.app.Questions == nil || sessionID == "" || threadID == "" {
		return nil
	}
	client := w.cloudQuestionClient()
	if client == nil {
		return nil
	}
	if id := w.localThreadDeviceID(threadID); id != "" {
		client = client.WithDeviceID(id)
	}
	w.cloudQuestionMu.Lock()
	if w.cloudQuestions == nil {
		w.cloudQuestions = make(map[string]*cloudQuestionWatch)
	}
	if cur := w.cloudQuestions[sessionID]; cur != nil && cur.threadID == threadID {
		cur.setRunID(runID)
		if runID == "" {
			cur.mu.Lock()
			cur.followThread = true
			cur.mu.Unlock()
		}
		w.cloudQuestionMu.Unlock()
		return cur
	}
	old := w.cloudQuestions[sessionID]
	delete(w.cloudQuestions, sessionID)
	ctx, cancel := context.WithCancel(context.Background())
	watch := &cloudQuestionWatch{
		sessionID:    sessionID,
		threadID:     threadID,
		runID:        runID,
		followThread: runID == "",
		cancel:       cancel,
	}
	w.cloudQuestions[sessionID] = watch
	w.cloudQuestionMu.Unlock()
	if old != nil {
		old.cancel()
		w.clearCloudQuestion(old)
	}
	go w.runCloudQuestionWatch(ctx, client, watch)
	return watch
}

// finishCloudQuestionWatch stops the watcher when the run that owns it
// ends, but leaves a newer watch for the same session alone.
func (w *AppWorkspace) finishCloudQuestionWatch(watch *cloudQuestionWatch, runID string) {
	if w == nil || watch == nil {
		return
	}
	if runID != "" && watch.currentRunID() != runID {
		// A newer run on the same thread took over this watch.
		return
	}
	w.stopCloudQuestionWatch(watch.sessionID, watch)
}

// stopCloudQuestionWatch stops the watcher for one session and clears any
// question form it opened.
func (w *AppWorkspace) stopCloudQuestionWatch(sessionID string, only *cloudQuestionWatch) {
	if w == nil || w.app == nil {
		return
	}
	w.cloudQuestionMu.Lock()
	cur := w.cloudQuestions[sessionID]
	if cur != nil && (only == nil || cur == only) {
		delete(w.cloudQuestions, sessionID)
	} else {
		cur = nil
	}
	w.cloudQuestionMu.Unlock()
	if cur == nil {
		return
	}
	cur.cancel()
	w.clearCloudQuestion(cur)
}

func (w *AppWorkspace) cloudQuestionClient() *cloud.Client {
	apiKey := strings.TrimSpace(os.Getenv("DECA_API_KEY"))
	if apiKey == "" && strings.TrimSpace(cloud.SessionCredential()) == "" {
		return nil
	}
	return cloud.NewClient(cloud.APIBaseURL(), apiKey, os.Getenv("DECA_AGENT_WORKER_TOKEN"))
}

func (w *AppWorkspace) runCloudQuestionWatch(ctx context.Context, client *cloud.Client, watch *cloudQuestionWatch) {
	defer w.stopCloudQuestionWatch(watch.sessionID, watch)
	ticker := time.NewTicker(cloudQuestionPollInterval)
	defer ticker.Stop()
	for {
		done, err := w.pollCloudQuestion(ctx, client, watch)
		if ctx.Err() != nil {
			return
		}
		if err != nil {
			slog.Debug("Failed to read a cloud thread question", "thread", watch.threadID, "error", err)
		}
		if done {
			return
		}
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
		}
	}
}

func (w *AppWorkspace) pollCloudQuestion(ctx context.Context, client *cloud.Client, watch *cloudQuestionWatch) (bool, error) {
	info, err := client.HubGetQuestion(ctx, watch.threadID)
	if err != nil {
		var hubErr *cloud.HubHTTPError
		if errors.As(err, &hubErr) && (hubErr.Status == 401 || hubErr.Status == 403 || hubErr.Status == 404) {
			w.clearCloudQuestion(watch)
			return true, err
		}
		return false, err
	}
	runID := hubIDString(info.RunID)
	if runID != "" {
		watch.setRunID(runID)
	}
	state := strings.ToLower(strings.TrimSpace(info.State))
	pendingRaw := info.Pending()
	if hubRunFinished(state) {
		// A stopped run has no pending question. Drop any form the
		// watcher opened. A thread-level watcher keeps polling because
		// the same open thread can start another run and ask again;
		// a run-owned watcher stops with its run.
		w.clearCloudQuestion(watch)
		return !watch.followsThread(), nil
	}
	if pendingRaw == nil {
		w.clearCloudQuestion(watch)
		return false, nil
	}
	q := cloud.ParseHubQuestion(pendingRaw)
	if q == nil {
		w.clearCloudQuestion(watch)
		return false, nil
	}
	w.presentCloudQuestion(client, watch, q, runID)
	return false, nil
}

// presentCloudQuestion opens the same question form a local question uses.
// The form blocks in [question.Service] until the user answers here or the
// watcher clears it when the hub reports the question is gone.
func (w *AppWorkspace) presentCloudQuestion(client *cloud.Client, watch *cloudQuestionWatch, q *cloud.HubQuestion, runID string) {
	batchID := cloudQuestionBatchID(watch.threadID, q, runID)
	watch.mu.Lock()
	if watch.batchID == batchID || watch.handledID == batchID {
		watch.mu.Unlock()
		return
	}
	oldBatch := watch.batchID
	watch.batchID = batchID
	watch.mu.Unlock()
	if oldBatch != "" && oldBatch != batchID {
		w.app.Questions.Cancel(oldBatch)
	}
	go func() {
		req := cloudQuestionRequest(q, batchID, watch.sessionID, watch.threadID)
		answers, err := w.app.Questions.Ask(context.Background(), req)
		targetRunID := watch.currentRunID()
		if targetRunID == "" {
			targetRunID = runID
		}
		if err != nil {
			if !errors.Is(err, question.ErrCancelled) {
				slog.Debug("Cloud question form closed with an error", "thread", watch.threadID, "error", err)
				watch.mu.Lock()
				if watch.batchID == batchID {
					watch.batchID = ""
					watch.handledID = batchID
				}
				watch.mu.Unlock()
				return
			}
			if watch.consumeHubCleared(batchID) {
				return
			}
			// The user dismissed the form: decline through the same
			// answer route so the waiting run continues and the pending
			// question clears.
			watch.mu.Lock()
			watch.batchID = ""
			watch.handledID = batchID
			watch.mu.Unlock()
			if _, herr := client.HubAnswer(context.Background(), watch.threadID, targetRunID, q.AnswerPayload("", "", "cancel")); herr != nil {
				slog.Warn("Failed to decline a cloud question", "thread", watch.threadID, "error", herr)
				watch.mu.Lock()
				if watch.handledID == batchID {
					watch.handledID = ""
				}
				watch.mu.Unlock()
			}
			return
		}
		if len(answers) == 0 {
			return
		}
		payload := cloudAnswerFor(q, answers[0])
		watch.mu.Lock()
		watch.batchID = ""
		watch.handledID = batchID
		watch.mu.Unlock()
		if _, herr := client.HubAnswer(context.Background(), watch.threadID, targetRunID, payload); herr != nil {
			slog.Warn("Failed to answer a cloud question", "thread", watch.threadID, "error", herr)
			watch.mu.Lock()
			if watch.handledID == batchID {
				watch.handledID = ""
			}
			watch.mu.Unlock()
		}
	}()
}

// clearCloudQuestion closes the local question form when the hub no longer
// reports a pending question, or when the run stops or is cancelled.
func (w *AppWorkspace) clearCloudQuestion(watch *cloudQuestionWatch) {
	if w == nil || w.app == nil || w.app.Questions == nil || watch == nil {
		return
	}
	watch.mu.Lock()
	batchID := watch.batchID
	if batchID != "" {
		if watch.hubCleared == nil {
			watch.hubCleared = make(map[string]bool)
		}
		watch.hubCleared[batchID] = true
	}
	watch.batchID = ""
	watch.handledID = ""
	watch.mu.Unlock()
	if batchID != "" {
		w.app.Questions.Cancel(batchID)
	}
}

func cloudQuestionBatchID(threadID string, q *cloud.HubQuestion, runID string) string {
	id := ""
	if q != nil {
		id = q.ID
	}
	if id == "" {
		id = runID
	}
	if id == "" {
		id = "pending"
	}
	return "cloud:" + threadID + ":" + id
}

// cloudQuestionRequest maps a hub question onto the request shape the normal
// chat question form already draws.
func cloudQuestionRequest(q *cloud.HubQuestion, batchID, sessionID, threadID string) question.Request {
	text := strings.TrimSpace(q.Prompt)
	if text == "" {
		switch {
		case strings.Contains(strings.ToLower(q.Method), "permission"):
			text = "Allow this action on the cloud machine?"
		case strings.Contains(strings.ToLower(q.Method), "elicitation"):
			text = "The cloud agent needs your input."
		default:
			text = "The cloud agent is waiting for your answer."
		}
	}
	title := strings.TrimSpace(q.Title)
	desc := "This answer goes to the cloud agent on this thread."
	if title != "" {
		desc = oneLine(title, question.MaxDescriptionLength)
	}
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
			} else {
				qq.Type = question.TypeFreeText
			}
		}
	} else {
		qq.Type = question.TypeFreeText
	}
	reqSession := sessionID
	if reqSession == "" {
		reqSession = threadID
	}
	return question.Request{
		ID:        batchID,
		SessionID: reqSession,
		Questions: []question.Question{qq},
	}
}

// cloudAnswerFor maps a form answer back to the hub's answer body.
func cloudAnswerFor(q *cloud.HubQuestion, ans question.Answer) map[string]any {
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
	if q == nil {
		return map[string]any{"action": action, "answer": firstNonEmpty(optionID, text)}
	}
	return q.AnswerPayload(optionID, text, action)
}

func hubRunFinished(state string) bool {
	switch state {
	case "done", "completed", "complete", "failed", "error", "cancelled",
		"canceled", "stopped", "aborted", "expired", "ended", "idle":
		return true
	}
	return false
}

func hubIDString(v any) string {
	switch t := v.(type) {
	case string:
		return strings.TrimSpace(t)
	case fmt.Stringer:
		return strings.TrimSpace(t.String())
	}
	return ""
}

func oneLine(s string, max int) string {
	s = strings.Join(strings.Fields(strings.TrimSpace(s)), " ")
	if s == "" {
		return ""
	}
	if len(s) <= max {
		return s
	}
	if max <= 1 {
		return s[:max]
	}
	return strings.TrimSpace(s[:max-1]) + "…"
}

func firstNonEmpty(values ...string) string {
	for _, v := range values {
		if strings.TrimSpace(v) != "" {
			return v
		}
	}
	return ""
}
