package app

// The account owns every conversation and every turn (GenLabsAI/star#52).
//
// A thread is one session, and a run is one turn inside it. Messages
// append as they are created or finished (see threads.MessageService), a
// run starts when the user sends a prompt, turns waiting when the agent
// asks a person for permission or an answer, and reaches its final state
// on the authoritative RunComplete signal.
//
// A helper inside a run (a subagent session) is recorded on the same
// thread with its own state. The live API has a helper table but no route
// to it, so its state travels as an append-only helper_run event, which
// keeps the state with no client attached.
//
// Signed out, the recorder is inert and this watcher does nothing.

import (
	"context"
	"log/slog"
	"os"
	"strings"

	"github.com/charmbracelet/crush/internal/pubsub"
	"github.com/charmbracelet/crush/internal/threads"
)

// titleSessionPrefix marks the session that only writes a conversation
// title. It is not a conversation of its own.
const titleSessionPrefix = "title-"

// attachThreads builds the account recorder for this workspace and puts
// the message store in front of it. It never fails the app: a missing
// sign-in, or a folder with no git remote, leaves the local store as the
// only transcript, exactly as before.
func (app *App) attachThreads(ctx context.Context) {
	cfg := app.config.Config()
	machine, _ := os.Hostname()
	recorder := threads.NewRecorder(cfg.Options.DataDirectory, app.config.WorkingDir(), machine)
	recorder.SetSessionInfo(app.sessionThreadInfo)
	if err := recorder.Attach(ctx); err != nil {
		slog.Info("Threads stay on this machine", "reason", err)
	}
	app.Threads = recorder
	app.Messages = threads.WrapMessages(app.Messages, recorder)
}

// sessionThreadInfo tells the recorder what a session is: a conversation,
// a helper inside one, or an internal title session.
func (app *App) sessionThreadInfo(ctx context.Context, sessionID string) threads.SessionInfo {
	info := threads.SessionInfo{Internal: strings.HasPrefix(sessionID, titleSessionPrefix)}
	if info.Internal {
		return info
	}
	sess, err := app.Sessions.Get(ctx, sessionID)
	if err != nil {
		return info
	}
	info.ParentID = sess.ParentSessionID
	info.Title = sess.Title
	if coord := app.Agent(); coord != nil {
		if model, err := coord.SessionModel(ctx, sessionID); err == nil {
			info.Model = model.ModelCfg.Model
		}
	}
	return info
}

// startThreadWatcher records run and helper state from the events the app
// already publishes. It reads no turn internals; it only names the state
// a turn or a helper is in.
func (app *App) startThreadWatcher(ctx context.Context) {
	recorder := app.Threads
	if recorder == nil || !recorder.SignedIn() {
		return
	}
	completions := app.runCompletions.Subscribe(ctx)
	permissions := app.Permissions.Subscribe(ctx)
	questions := app.Questions.Subscribe(ctx)
	sessions := app.Sessions.Subscribe(ctx)

	go func() {
		for {
			select {
			case <-ctx.Done():
				return
			case event, ok := <-sessions:
				if !ok {
					return
				}
				// A helper session exists from the moment it is created,
				// even before it says anything.
				if event.Type != pubsub.CreatedEvent {
					continue
				}
				sess := event.Payload
				if sess.ParentSessionID == "" {
					continue
				}
				info := app.sessionThreadInfo(ctx, sess.ID)
				if info.Internal {
					continue
				}
				recorder.RecordHelperState(ctx, sess.ID, info, threads.RunCreated)
			case event, ok := <-completions:
				if !ok {
					return
				}
				run := event.Payload
				state := runStateFor(run.Error, run.Cancelled)
				info := app.sessionThreadInfo(ctx, run.SessionID)
				if info.ParentID != "" && !info.Internal {
					recorder.RecordHelperState(ctx, run.SessionID, info, state)
					continue
				}
				recorder.FinishRun(ctx, run.SessionID, run.Error, run.Cancelled)
			case event, ok := <-permissions:
				if !ok {
					return
				}
				app.recordWaiting(ctx, event.Payload.SessionID)
			case event, ok := <-questions:
				if !ok {
					return
				}
				app.recordWaiting(ctx, event.Payload.SessionID)
			}
		}
	}()
}

// recordWaiting marks the turn, or the helper, as waiting on a person.
func (app *App) recordWaiting(ctx context.Context, sessionID string) {
	if sessionID == "" {
		return
	}
	recorder := app.Threads
	if recorder == nil {
		return
	}
	info := app.sessionThreadInfo(ctx, sessionID)
	if info.ParentID != "" && !info.Internal {
		recorder.RecordHelperState(ctx, sessionID, info, threads.RunWaiting)
		return
	}
	recorder.RunWaiting(ctx, sessionID)
}

// runStateFor names the final state of a turn.
func runStateFor(errText string, cancelled bool) string {
	switch {
	case errText != "" && cancelled:
		return threads.RunStopped
	case errText != "":
		return threads.RunFailed
	case cancelled:
		return threads.RunStopped
	}
	return threads.RunDone
}
