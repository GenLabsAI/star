package threads

// Teams let several accounts share Star threads (GenLabsAI/star#105).
//
// A team owns projects. A thread in a team project is visible to every
// team member. Members have one of three roles: owner, admin or member.
// The server decides what a caller may do in a thread and returns that
// role and its permissions with the thread. This file reads and writes
// the team routes and turns the returned permissions into plain answers.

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

// TeamMember is one account on a team, with its role there.
type TeamMember struct {
	ID        string `json:"id,omitempty"`
	TeamID    string `json:"team_id,omitempty"`
	Email     string `json:"email"`
	Role      string `json:"role"`
	CreatedAt string `json:"created_at,omitempty"`
}

// TeamProject is one project linked to a team.
type TeamProject struct {
	TeamID     string `json:"team_id,omitempty"`
	ProjectKey string `json:"project_key"`
	Name       string `json:"name,omitempty"`
	CreatedAt  string `json:"created_at,omitempty"`
}

// Invite is a link that lets one new person join a team with a role.
// The token is shown once, when the link is made.
type Invite struct {
	ID         string `json:"id,omitempty"`
	TeamID     string `json:"team_id,omitempty"`
	Email      string `json:"email,omitempty"`
	Role       string `json:"role,omitempty"`
	Token      string `json:"token"`
	AcceptPath string `json:"accept_path,omitempty"`
	URL        string `json:"url,omitempty"`
	AcceptURL  string `json:"accept_url,omitempty"`
	ExpiresAt  string `json:"expires_at,omitempty"`
}

// Link is the invite link a person can share. It is built from the
// server's URL or accept path when one is present.
func (i Invite) Link(baseURL string) string {
	for _, value := range []string{i.URL, i.AcceptURL} {
		if strings.TrimSpace(value) != "" {
			return strings.TrimSpace(value)
		}
	}
	base := strings.TrimRight(baseURL, "/")
	if strings.TrimSpace(i.AcceptPath) != "" {
		path := i.AcceptPath
		if !strings.HasPrefix(path, "/") {
			path = "/" + path
		}
		return base + path
	}
	if i.Token != "" {
		return base + teamsRoute + "/invites/" + url.PathEscape(i.Token)
	}
	return ""
}

// AcceptedInvite is what accepting an invite returns: the team joined
// and the role the person now has there.
type AcceptedInvite struct {
	Team Team   `json:"team"`
	Role string `json:"role,omitempty"`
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

// CreateTeam makes a new team owned by the signed-in account.
func (c *Client) CreateTeam(ctx context.Context, name string) (Team, error) {
	name = strings.TrimSpace(name)
	if name == "" {
		return Team{}, fmt.Errorf("A team needs a name.")
	}
	body, status, err := c.do(ctx, http.MethodPost, teamsRoute, nil, map[string]any{"name": name})
	if err != nil {
		return Team{}, err
	}
	if status == http.StatusForbidden {
		return Team{}, forbidden("You cannot make a team with this account.")
	}
	if status != http.StatusCreated && status != http.StatusOK {
		return Team{}, &StatusError{Status: status, Body: string(body)}
	}
	var wrapper struct {
		Team Team `json:"team"`
	}
	if err := json.Unmarshal(body, &wrapper); err != nil {
		return Team{}, fmt.Errorf("Failed to decode the new team: %w", err)
	}
	if wrapper.Team.ID == "" && wrapper.Team.Name == "" {
		var direct Team
		if err := json.Unmarshal(body, &direct); err != nil || direct.ID == "" {
			return Team{}, fmt.Errorf("Team create returned no team: %s", truncateBody(string(body)))
		}
		return direct, nil
	}
	return wrapper.Team, nil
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

// TeamMembers lists every account on one team. Any member of the team,
// including a viewer, can read the full list.
func (c *Client) TeamMembers(ctx context.Context, teamID string) ([]TeamMember, error) {
	path := teamsRoute + "/" + url.PathEscape(teamID) + "/members"
	body, status, err := c.do(ctx, http.MethodGet, path, nil, nil)
	if err != nil {
		return nil, err
	}
	if status == http.StatusForbidden || status == http.StatusNotFound {
		return nil, forbidden("You cannot see this team's members.")
	}
	if status != http.StatusOK {
		return nil, &StatusError{Status: status, Body: string(body)}
	}
	var wrapper struct {
		Members []TeamMember `json:"members"`
	}
	if err := json.Unmarshal(body, &wrapper); err != nil {
		return nil, fmt.Errorf("Failed to decode the team members: %w", err)
	}
	return wrapper.Members, nil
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

// apiErrorText reads the "error" sentence from a JSON error body.
func apiErrorText(body []byte) string {
	var payload struct {
		Error string `json:"error"`
	}
	if json.Unmarshal(body, &payload) != nil {
		return ""
	}
	return strings.TrimSpace(payload.Error)
}

// plainInviteError turns an invite refusal into a sentence a person can
// act on.
func plainInviteError(status int, body []byte) error {
	switch strings.ToLower(apiErrorText(body)) {
	case "invite is for a different email":
		return forbidden("This invite is for a different email address. Sign in with the email it was sent to.")
	case "email must be verified to accept a team invite":
		return forbidden("Verify your email address before you join this team.")
	case "invite link has expired":
		return forbidden("This invite link has expired. Ask for a new one.")
	case "invite link was revoked":
		return forbidden("This invite link was turned off.")
	case "invite link has already been used":
		return forbidden("This invite link has already been used.")
	case "invite link not found":
		return forbidden("This invite link was not found.")
	case "invite role is not allowed":
		return forbidden("This invite role cannot be used.")
	}
	switch status {
	case http.StatusForbidden:
		return forbidden("You cannot join with this invite link.")
	case http.StatusNotFound:
		return forbidden("This invite link was not found.")
	case http.StatusGone:
		return forbidden("This invite link is no longer valid. Ask for a new one.")
	case http.StatusConflict:
		return forbidden("This invite link has already been used.")
	}
	return &StatusError{Status: status, Body: string(body)}
}

// CreateTeamInvite makes an invite link for one email address on a team.
// Only a team owner or admin can do this. The link is returned once and
// only the signed-in account with that verified email can accept it.
func (c *Client) CreateTeamInvite(ctx context.Context, teamID, email, role string) (Invite, error) {
	email = strings.ToLower(strings.TrimSpace(email))
	if email == "" {
		return Invite{}, fmt.Errorf("An invite needs an email address.")
	}
	role = strings.ToLower(strings.TrimSpace(role))
	if role == "" {
		role = RoleMember
	}
	if role != RoleMember && role != RoleAdmin && role != RoleViewer {
		return Invite{}, fmt.Errorf("An invite role must be member, admin or viewer.")
	}
	path := teamsRoute + "/" + url.PathEscape(teamID) + "/invites"
	body, status, err := c.do(ctx, http.MethodPost, path, nil, map[string]any{"email": email, "role": role})
	if err != nil {
		return Invite{}, err
	}
	if status == http.StatusForbidden {
		if text := strings.ToLower(apiErrorText(body)); text != "" && text != "forbidden" {
			return Invite{}, forbidden("You cannot make an invite link for this team.")
		}
		return Invite{}, forbidden("Only a team owner or admin can make an invite link.")
	}
	if status == http.StatusBadRequest {
		return Invite{}, fmt.Errorf("Enter a valid email address for the invite.")
	}
	if status == http.StatusNotFound {
		return Invite{}, forbidden("This team was not found.")
	}
	if status != http.StatusCreated && status != http.StatusOK {
		return Invite{}, &StatusError{Status: status, Body: string(body)}
	}
	var wrapper struct {
		Invite
		InviteNested *Invite `json:"invite"`
		TeamID       string  `json:"team_id"`
	}
	if err := json.Unmarshal(body, &wrapper); err != nil {
		return Invite{}, fmt.Errorf("Failed to decode the invite link: %w", err)
	}
	invite := wrapper.Invite
	if wrapper.InviteNested != nil {
		if invite.ID == "" {
			invite.ID = wrapper.InviteNested.ID
		}
		if invite.TeamID == "" {
			invite.TeamID = wrapper.InviteNested.TeamID
		}
		if invite.Email == "" {
			invite.Email = wrapper.InviteNested.Email
		}
		if invite.Role == "" {
			invite.Role = wrapper.InviteNested.Role
		}
		if invite.Token == "" {
			invite.Token = wrapper.InviteNested.Token
		}
		if invite.AcceptPath == "" {
			invite.AcceptPath = wrapper.InviteNested.AcceptPath
		}
		if invite.URL == "" {
			invite.URL = wrapper.InviteNested.URL
		}
		if invite.AcceptURL == "" {
			invite.AcceptURL = wrapper.InviteNested.AcceptURL
		}
		if invite.ExpiresAt == "" {
			invite.ExpiresAt = wrapper.InviteNested.ExpiresAt
		}
	}
	if invite.Token == "" {
		return Invite{}, fmt.Errorf("Invite create returned no token: %s", truncateBody(string(body)))
	}
	if invite.TeamID == "" {
		invite.TeamID = wrapper.TeamID
	}
	if invite.TeamID == "" {
		invite.TeamID = teamID
	}
	if invite.Role == "" {
		invite.Role = role
	}
	if invite.Email == "" {
		invite.Email = email
	}
	if link := invite.Link(c.baseURL); link != "" {
		invite.URL = link
	}
	return invite, nil
}

// AcceptTeamInvite accepts an invite by token or by full link.
func (c *Client) AcceptTeamInvite(ctx context.Context, tokenOrLink string) (AcceptedInvite, error) {
	token := inviteToken(tokenOrLink)
	if token == "" {
		return AcceptedInvite{}, fmt.Errorf("Accept needs an invite link or token.")
	}
	path := teamsRoute + "/invites/" + url.PathEscape(token) + "/accept"
	body, status, err := c.do(ctx, http.MethodPost, path, nil, map[string]any{})
	if err != nil {
		return AcceptedInvite{}, err
	}
	if status != http.StatusOK && status != http.StatusCreated {
		return AcceptedInvite{}, plainInviteError(status, body)
	}
	var accepted AcceptedInvite
	if err := json.Unmarshal(body, &accepted); err != nil {
		return AcceptedInvite{}, fmt.Errorf("Failed to decode the accepted invite: %w", err)
	}
	var wrapper struct {
		Team   *Team       `json:"team"`
		Member *TeamMember `json:"member"`
		Role   string      `json:"role"`
		Joined bool        `json:"joined"`
	}
	if err := json.Unmarshal(body, &wrapper); err == nil {
		if wrapper.Team != nil {
			accepted.Team = *wrapper.Team
		}
		if accepted.Role == "" {
			accepted.Role = wrapper.Role
		}
		if wrapper.Member != nil {
			if accepted.Team.ID == "" {
				accepted.Team.ID = wrapper.Member.TeamID
			}
			if accepted.Role == "" {
				accepted.Role = wrapper.Member.Role
			}
		}
	}
	return accepted, nil
}

// inviteToken pulls the secret part out of an invite link or returns the
// value as a token when it is already one.
func inviteToken(value string) string {
	value = strings.TrimSpace(value)
	if value == "" {
		return ""
	}
	if strings.Contains(value, "://") {
		if parsed, err := url.Parse(value); err == nil {
			if token := strings.TrimSpace(parsed.Query().Get("token")); token != "" {
				return token
			}
			value = parsed.Path
		}
	}
	if i := strings.Index(value, "/invites/"); i >= 0 {
		value = value[i+len("/invites/"):]
	}
	if i := strings.IndexAny(value, "?#"); i >= 0 {
		value = value[:i]
	}
	value = strings.Trim(value, "/")
	if i := strings.Index(value, "/"); i >= 0 {
		value = value[:i]
	}
	if decoded, err := url.PathUnescape(value); err == nil {
		value = decoded
	}
	return value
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

// CreateTeam makes a new team.
func (r *Recorder) CreateTeam(ctx context.Context, name string) (Team, error) {
	client, err := r.accountClientForTeam()
	if err != nil {
		return Team{}, err
	}
	return client.CreateTeam(ctx, name)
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

// TeamMembers lists every account on a team.
func (r *Recorder) TeamMembers(ctx context.Context, teamID string) ([]TeamMember, error) {
	client, err := r.accountClientForTeam()
	if err != nil {
		return nil, err
	}
	return client.TeamMembers(ctx, teamID)
}

// CreateTeamInvite makes an invite link for one email on a team.
func (r *Recorder) CreateTeamInvite(ctx context.Context, teamID, email, role string) (Invite, error) {
	client, err := r.accountClientForTeam()
	if err != nil {
		return Invite{}, err
	}
	return client.CreateTeamInvite(ctx, teamID, email, role)
}

// AcceptTeamInvite accepts an invite by token or link.
func (r *Recorder) AcceptTeamInvite(ctx context.Context, tokenOrLink string) (AcceptedInvite, error) {
	client, err := r.accountClientForTeam()
	if err != nil {
		return AcceptedInvite{}, err
	}
	return client.AcceptTeamInvite(ctx, tokenOrLink)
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
