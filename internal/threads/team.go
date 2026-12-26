package threads

// Teams let several accounts share Star threads (GenLabsAI/star#105).
//
// A team owns projects. A thread in a team project is visible to every
// team member. Members have one of three roles: owner, admin or member.
// The server decides what a caller may do in a thread and returns that
// role and its permissions with the thread. All team management happens
// on the website; the terminal only reads the account's team threads.
// This file reads the team routes and turns the returned permissions
// into plain answers.

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/url"
	"strings"
)

const (
	teamsRoute = "/deca/v1/teams"

	// Role names kept in step with the API.
	RoleOwner  = "owner"
	RoleAdmin  = "admin"
	RoleMember = "member"
	RoleViewer = "viewer"

	// Permission names kept in step with the API.
	PermissionRead   = "read"
	PermissionPrompt = "prompt"
	PermissionAnswer = "answer"
	PermissionCancel = "cancel"

	// ReadOnlyTeamThreadMessage is what a viewer sees when they try to
	// prompt or answer in a team thread.
	ReadOnlyTeamThreadMessage = "You can only read this team thread."
)

// Team is one team the signed-in account belongs to.
type Team struct {
	ID          string `json:"id"`
	Name        string `json:"name"`
	Role        string `json:"role,omitempty"`
	OwnerID     string `json:"owner_id,omitempty"`
	OwnerEmail  string `json:"owner_email,omitempty"`
	MemberCount int    `json:"member_count,omitempty"`
	CreatedAt   string `json:"created_at,omitempty"`
}

// TeamProject is one project linked to a team.
type TeamProject struct {
	TeamID     string `json:"team_id,omitempty"`
	ProjectKey string `json:"project_key"`
	Name       string `json:"name,omitempty"`
	CreatedAt  string `json:"created_at,omitempty"`
}

// PermissionList is a permission set from the API. The server may send a
// list of names or a map of name to bool. Permission names arrive either
// bare ("prompt") or with the server's can_ prefix ("can_prompt"); both
// spell the same permission here.
type PermissionList []string

// normalizePermissionName maps the API's permission names onto the bare
// names Access.Has checks. The backend returns a can_<action> map, while
// older routes returned bare names.
func normalizePermissionName(name string) string {
	name = strings.ToLower(strings.TrimSpace(name))
	name = strings.TrimPrefix(name, "can_")
	if name == "view" {
		return PermissionRead
	}
	return name
}

func (p *PermissionList) UnmarshalJSON(data []byte) error {
	trimmed := strings.TrimSpace(string(data))
	if trimmed == "" || trimmed == "null" {
		return nil
	}
	var list []string
	if err := json.Unmarshal(data, &list); err == nil {
		names := make([]string, 0, len(list))
		for _, name := range list {
			if name = normalizePermissionName(name); name != "" {
				names = append(names, name)
			}
		}
		*p = PermissionList(names)
		return nil
	}
	var flags map[string]bool
	if err := json.Unmarshal(data, &flags); err == nil {
		names := make([]string, 0, len(flags))
		for name, allowed := range flags {
			if allowed {
				if name = normalizePermissionName(name); name != "" {
					names = append(names, name)
				}
			}
		}
		*p = PermissionList(names)
		return nil
	}
	var single string
	if err := json.Unmarshal(data, &single); err == nil {
		for _, part := range strings.Split(single, ",") {
			if part = normalizePermissionName(part); part != "" {
				*p = append(*p, part)
			}
		}
		return nil
	}
	return fmt.Errorf("permissions must be a list or map")
}

// Access is what a caller may do in a thread, as the server reported it.
// Team is the team name for a team thread, for the chat view to show
// alongside the role.
type Access struct {
	Role        string         `json:"role,omitempty"`
	Permissions PermissionList `json:"permissions,omitempty"`
	Team        string         `json:"team,omitempty"`
	Visibility  string         `json:"visibility,omitempty"`
}

// VisibilityLabel is the plain word for who can see the thread.
func (a Access) VisibilityLabel() string {
	switch strings.ToLower(strings.TrimSpace(a.Visibility)) {
	case "private":
		return "private"
	case "public", "team-public":
		return "team-public"
	}
	return ""
}

// Has reports whether the access carries one permission. When the server
// sends no permission list, the role decides: owner, admin and member can
// work in the thread; viewer can only read.
func (a Access) Has(permission string) bool {
	if len(a.Permissions) > 0 {
		want := normalizePermissionName(permission)
		for _, p := range a.Permissions {
			if normalizePermissionName(p) == want {
				return true
			}
		}
		return false
	}
	switch strings.ToLower(strings.TrimSpace(a.Role)) {
	case RoleViewer, "view", "comment", "read", "read-only", "readonly", "guest":
		return false
	}
	// An empty role is the caller's own thread. owner, admin and member
	// can prompt, answer and cancel by default.
	return true
}

// CanPrompt reports whether the caller may send a prompt in the thread.
func (a Access) CanPrompt() bool { return a.Has(PermissionPrompt) }

// CanAnswer reports whether the caller may answer a run or a question.
func (a Access) CanAnswer() bool { return a.Has(PermissionAnswer) }

// CanCancel reports whether the caller may cancel a run.
func (a Access) CanCancel() bool { return a.Has(PermissionCancel) }

// ReadOnly reports whether the caller can only read the thread.
func (a Access) ReadOnly() bool { return !a.CanPrompt() && !a.CanAnswer() }

// RefusalMessage is the plain sentence a read-only member sees.
func (a Access) RefusalMessage() string { return ReadOnlyTeamThreadMessage }

// ForbiddenError is a 403 from the API, said in plain words.
type ForbiddenError struct {
	Message string
}

func (e *ForbiddenError) Error() string { return e.Message }

func forbidden(message string) error { return &ForbiddenError{Message: message} }

// accountError is the plain message for a caller who is not signed in.
func accountError() error {
	return fmt.Errorf("Teams need a sign-in: run `star login`, or set DECA_API_KEY")
}

// accountClientForTeam returns the signed-in client, or a plain error.
func (r *Recorder) accountClientForTeam() (*Client, error) {
	client, ok := r.accountClient()
	if !ok || client == nil {
		return nil, accountError()
	}
	return client, nil
}

// Teams lists the teams the signed-in account belongs to.
func (c *Client) Teams(ctx context.Context) ([]Team, error) {
	body, status, err := c.do(ctx, http.MethodGet, teamsRoute, nil, nil)
	if err != nil {
		return nil, err
	}
	if status == http.StatusForbidden {
		return nil, forbidden("You cannot see this account's teams.")
	}
	if status != http.StatusOK {
		return nil, &StatusError{Status: status, Body: string(body)}
	}
	var wrapper struct {
		Teams []Team `json:"teams"`
	}
	if err := json.Unmarshal(body, &wrapper); err == nil && wrapper.Teams != nil {
		return wrapper.Teams, nil
	}
	var list []Team
	if err := json.Unmarshal(body, &list); err != nil {
		return nil, fmt.Errorf("Failed to decode the team list: %w", err)
	}
	return list, nil
}

// TeamProjects lists the projects linked to one team.
func (c *Client) TeamProjects(ctx context.Context, teamID string) ([]TeamProject, error) {
	path := teamsRoute + "/" + url.PathEscape(teamID) + "/projects"
	body, status, err := c.do(ctx, http.MethodGet, path, nil, nil)
	if err != nil {
		return nil, err
	}
	if status == http.StatusForbidden {
		return nil, forbidden("You cannot see this team's projects.")
	}
	if status != http.StatusOK {
		return nil, &StatusError{Status: status, Body: string(body)}
	}
	var wrapper struct {
		Projects []TeamProject `json:"projects"`
	}
	if err := json.Unmarshal(body, &wrapper); err != nil {
		return nil, fmt.Errorf("Failed to decode the team projects: %w", err)
	}
	return wrapper.Projects, nil
}

// TeamThreads lists the threads in one team's projects the caller can
// see: every team-public thread, plus the caller's own or directly
// shared private threads in those project keys. Private threads that
// belong to someone else are never returned.
func (c *Client) TeamThreads(ctx context.Context, teamID string) ([]Thread, error) {
	path := teamsRoute + "/" + url.PathEscape(teamID) + "/threads"
	body, status, err := c.do(ctx, http.MethodGet, path, nil, nil)
	if err != nil {
		return nil, err
	}
	if status == http.StatusForbidden {
		return nil, forbidden("You cannot see this team's threads.")
	}
	if status != http.StatusOK {
		return nil, &StatusError{Status: status, Body: string(body)}
	}
	var wrapper struct {
		Threads []Thread `json:"threads"`
	}
	if err := json.Unmarshal(body, &wrapper); err != nil {
		return nil, fmt.Errorf("Failed to decode the team threads: %w", err)
	}
	threads := wrapper.Threads
	for i := range threads {
		if threads[i].Visibility == "" {
			threads[i].Visibility = "public"
		}
	}
	seen := make(map[string]bool, len(threads))
	for _, thread := range threads {
		seen[thread.ID] = true
	}
	projects, perr := c.TeamProjects(ctx, teamID)
	if perr != nil || len(projects) == 0 {
		return threads, nil
	}
	keys := make(map[string]bool, len(projects))
	for _, project := range projects {
		keys[project.ProjectKey] = true
	}
	all, lerr := c.ListThreads(ctx, "", "")
	if lerr != nil {
		return threads, nil
	}
	for _, thread := range all {
		if seen[thread.ID] || !keys[thread.ProjectKey] {
			continue
		}
		if thread.Visibility == "" {
			thread.Visibility = "private"
		}
		seen[thread.ID] = true
		threads = append(threads, thread)
	}
	return threads, nil
}

func truncateBody(body string) string {
	body = strings.TrimSpace(body)
	if len(body) > 300 {
		body = body[:300] + "..."
	}
	return body
}

// Teams lists the account's teams through the recorder's client.
func (r *Recorder) Teams(ctx context.Context) ([]Team, error) {
	client, err := r.accountClientForTeam()
	if err != nil {
		return nil, err
	}
	return client.Teams(ctx)
}

// TeamProjects lists a team's linked projects.
func (r *Recorder) TeamProjects(ctx context.Context, teamID string) ([]TeamProject, error) {
	client, err := r.accountClientForTeam()
	if err != nil {
		return nil, err
	}
	return client.TeamProjects(ctx, teamID)
}

// TeamThreads lists a team's threads the caller can see.
func (r *Recorder) TeamThreads(ctx context.Context, teamID string) ([]Thread, error) {
	client, err := r.accountClientForTeam()
	if err != nil {
		return nil, err
	}
	return client.TeamThreads(ctx, teamID)
}

// ThreadAccess reads a thread's role and permissions from the account.
func (r *Recorder) ThreadAccess(ctx context.Context, threadID string) (Access, error) {
	client, err := r.accountClientForTeam()
	if err != nil {
		return Access{}, err
	}
	snapshot, err := client.GetThread(ctx, threadID, 0)
	if err != nil {
		return Access{}, err
	}
	return snapshot.Access(), nil
}
