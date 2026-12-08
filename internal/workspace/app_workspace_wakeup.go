package workspace

import (
	"context"
	"fmt"
	"log/slog"

	"github.com/charmbracelet/crush/internal/agent"
)

// wakeupDispatcherProvider is implemented by coordinators exposing
// their durable wakeup dispatcher.
type wakeupDispatcherProvider interface {
	WakeupDispatcher() *agent.WakeupScheduler
}

// wakeupExecutorSetter is implemented by coordinators that expose
// their durable wakeup dispatcher. It is asserted, not part of the
// Coordinator interface, so test doubles are unaffected.
type wakeupExecutorSetter interface {
	SetWakeupExecutor(agent.WakeupExecutor)
}

// ArmWakeupTimers arms in-process timers for every stored schedule,
// / including catch-up fires for overdue ones. Call it once in
// long-lived hosts (TUI, ACP, `wakeup serve`) after init. One-shot
// commands (`wakeup run`, `trigger`, `list`) must not arm: they reap
// explicitly, and a catch-up timer in an exiting process would steal
// the claim and die mid-turn.
func (w *AppWorkspace) ArmWakeupTimers(ctx context.Context) error {
	if w.app == nil || w.app.AgentCoordinator == nil {
		return nil
	}
	provider, ok := w.app.AgentCoordinator.(wakeupDispatcherProvider)
	if !ok {
		return nil
	}
	return provider.WakeupDispatcher().ArmStored(ctx)
}

// StartWakeupDispatch routes fired wakeups through this workspace: cloud
// schedules run on the cloud machine, everything else runs as a normal local
// turn. A session that is already busy is left alone so a wakeup never
// cancels or interleaves with an in-flight turn; one-shot wakeups re-arm
// shortly after.
//
// It also dispatches the wakeups tools publish straight to the broker with no
// schedule behind them. The monitor tool is the one that does this, once per
// line of output and once when the watched process exits. Scheduled wakeups
// carry a ScheduleID and the scheduler runs them itself, so only scheduleless
// wakeups are picked up here; without this a monitor's output and exit reach
// the TUI but never the model.
func (w *AppWorkspace) StartWakeupDispatch(ctx context.Context) {
	if w.app == nil || w.app.AgentCoordinator == nil {
		return
	}
	setter, ok := w.app.AgentCoordinator.(wakeupExecutorSetter)
	if !ok {
		return
	}
	run := func(runCtx context.Context, sched agent.WakeupSchedule) error {
		if sched.SessionID == "" {
			return fmt.Errorf("Wakeup has no session")
		}
		if sched.Prompt == "" {
			return fmt.Errorf("Wakeup has no prompt")
		}
		if w.AgentIsSessionBusy(sched.SessionID) {
			return agent.ErrWakeupBusy
		}
		if sched.Cloud {
			return w.AgentRunCloud(runCtx, sched.SessionID, sched.Prompt)
		}
		return w.AgentRun(runCtx, sched.SessionID, sched.Prompt)
	}
	setter.SetWakeupExecutor(run)

	go func() {
		events := w.app.Wakeups().Subscribe(ctx)
		for {
			select {
			case <-ctx.Done():
				return
			case event, ok := <-events:
				if !ok {
					return
				}
				wakeup := event.Payload
				if wakeup.ScheduleID != "" || wakeup.Prompt == "" {
					continue
				}
				err := run(ctx, agent.WakeupSchedule{
					SessionID: wakeup.SessionID,
					Reason:    wakeup.Reason,
					Prompt:    wakeup.Prompt,
					Cloud:     wakeup.Cloud,
				})
				if err != nil {
					slog.Warn("Tool wakeup failed", "reason", wakeup.Reason, "error", err)
				}
			}
		}
	}()
}
