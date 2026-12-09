package app

// The account thread records what happens to a turn, not only what the
// transcript says (GenLabsAI/star#52).
//
// A run starts when a user prompt is created (see threads.MessageService),
// turns waiting when the agent asks a person for permission or an answer,
// and reaches its final state on the authoritative RunComplete signal.
// Signed out, the recorder is inert and this watcher does nothing.

import "context"

func (app *App) startThreadWatcher(ctx context.Context) {
	recorder := app.Threads
	if recorder == nil || !recorder.SignedIn() {
		return
	}
	completions := app.runCompletions.Subscribe(ctx)
	permissions := app.Permissions.Subscribe(ctx)
	questions := app.Questions.Subscribe(ctx)

	go func() {
		for {
			select {
			case <-ctx.Done():
				return
			case event, ok := <-completions:
				if !ok {
					return
				}
				run := event.Payload
				recorder.FinishRun(ctx, run.SessionID, run.Error, run.Cancelled)
			case event, ok := <-permissions:
				if !ok {
					return
				}
				recorder.RunWaiting(ctx, event.Payload.SessionID)
			case event, ok := <-questions:
				if !ok {
					return
				}
				recorder.RunWaiting(ctx, event.Payload.SessionID)
			}
		}
	}()
}
