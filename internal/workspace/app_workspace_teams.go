package workspace

import (
	"context"
	"errors"
	"fmt"
	"strings"

	"github.com/charmbracelet/crush/internal/session"
	"github.com/charmbracelet/crush/internal/threads"
)

// Teams let several accounts share Star threads (GenLabsAI/star#105).
// These methods are the workspace side of the team dialog and the team
// commands: read teams, projects and threads, make or accept invite
// links, and open a team thread in the normal chat view.

func (w *AppWorkspace) teamRecorder() (*threads.Recorder, error) {
	if w.app == nil || w.app.Threads == nil {
		return nil, errors.New("Teams need a local workspace.")
	}
	if !w.app.Threads.SignedIn() {
		return nil, errors.New("Teams need a sign-in: run `star login`, or set DECA_API_KEY")
	}
	return w.app.Threads, nil
}

// Teams lists the teams the signed-in account belongs to.
func (w *AppWorkspace) Teams(ctx context.Context) ([]threads.Team, error) {
	recorder, err := w.teamRecorder()
	if err != nil {
		return nil, err
	}
	return recorder.Teams(ctx)
}

// TeamProjects lists a team's projects.
func (w *AppWorkspace) TeamProjects(ctx context.Context, teamID string) ([]threads.TeamProject, error) {
	recorder, err := w.teamRecorder()
	if err != nil {
		return nil, err
	}
	return recorder.TeamProjects(ctx, teamID)
}

// TeamThreads lists a team's threads.
func (w *AppWorkspace) TeamThreads(ctx context.Context, teamID string) ([]threads.Thread, error) {
	recorder, err := w.teamRecorder()
	if err != nil {
		return nil, err
	}
	return recorder.TeamThreads(ctx, teamID)
}

// CreateTeam makes a new team.
func (w *AppWorkspace) CreateTeam(ctx context.Context, name string) (threads.Team, error) {
	recorder, err := w.teamRecorder()
	if err != nil {
		return threads.Team{}, err
	}
	return recorder.CreateTeam(ctx, name)
}

// TeamMembers lists every account on a team.
func (w *AppWorkspace) TeamMembers(ctx context.Context, teamID string) ([]threads.TeamMember, error) {
	recorder, err := w.teamRecorder()
	if err != nil {
		return nil, err
	}
	return recorder.TeamMembers(ctx, teamID)
}

// CreateTeamInvite makes an invite link for one email on a team.
func (w *AppWorkspace) CreateTeamInvite(ctx context.Context, teamID, email, role string) (threads.Invite, error) {
	recorder, err := w.teamRecorder()
	if err != nil {
		return threads.Invite{}, err
	}
	return recorder.CreateTeamInvite(ctx, teamID, email, role)
}

// AcceptTeamInvite joins a team with an invite link or token.
func (w *AppWorkspace) AcceptTeamInvite(ctx context.Context, tokenOrLink string) (threads.AcceptedInvite, error) {
	recorder, err := w.teamRecorder()
	if err != nil {
		return threads.AcceptedInvite{}, err
	}
	return recorder.AcceptTeamInvite(ctx, tokenOrLink)
}

// OpenTeamThread returns the local session that shows a team thread in
// the normal chat view, with the caller's role and permissions from the
// account. The transcript is imported before the session is returned.
func (w *AppWorkspace) OpenTeamThread(ctx context.Context, threadID, title string) (session.Session, threads.Access, error) {
	recorder, err := w.teamRecorder()
	if err != nil {
		return session.Session{}, threads.Access{}, err
	}
	if threadID == "" {
		return session.Session{}, threads.Access{}, errors.New("A team thread id is needed.")
	}
	access, err := recorder.ThreadAccess(ctx, threadID)
	if err != nil {
		return session.Session{}, threads.Access{}, err
	}
	sessionID := recorder.SessionForThread(threadID)
	if sessionID == "" {
		name := strings.TrimSpace(title)
		if name == "" {
			name = "Team thread"
		}
		sess, err := w.app.CreateSession(ctx, name)
		if err != nil {
			return session.Session{}, threads.Access{}, fmt.Errorf("Failed to open the team thread: %w", err)
		}
		if err := recorder.BindThread(sess.ID, threadID, "cloud"); err != nil {
			return session.Session{}, threads.Access{}, fmt.Errorf("Failed to record where the team thread lives: %w", err)
		}
		sessionID = sess.ID
	}
	if w.app.SessionRuntime != nil {
		if err := w.app.SessionRuntime.SetCloudSession(ctx, sessionID, ""); err != nil {
			return session.Session{}, threads.Access{}, fmt.Errorf("Failed to record cloud mode: %w", err)
		}
	}
	// The hub stream owns the live view and the account thread records the
	// events, so a local append would duplicate them.
	recorder.SuspendRecording(sessionID)
	if _, err := recorder.ImportThread(ctx, threads.Raw(w.app.Messages), sessionID, threadID); err != nil {
		return session.Session{}, threads.Access{}, err
	}
	sess, err := w.app.Sessions.Get(ctx, sessionID)
	return sess, access, err
}
