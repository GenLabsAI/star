package permission

import (
	"context"
	"encoding/json"
	"log/slog"
	"os"
	"path/filepath"
	"slices"
	"sync"
	"sync/atomic"

	"github.com/charmbracelet/crush/internal/csync"
	"github.com/charmbracelet/crush/internal/hooks"
	"github.com/charmbracelet/crush/internal/pubsub"
	"github.com/google/uuid"
)

// hookApprovalKey is the unexported context key used to mark a tool call as
// pre-approved by a PreToolUse hook. The value is the tool call ID so an
// approval can't be reused across calls that happen to share a context.
type hookApprovalKey struct{}

type hookDenialReasonKey struct{}

// WithHookApproval returns a context that marks the given tool call ID as
// pre-approved by a hook. When the permission service sees a matching
// request it short-circuits the normal prompt and grants immediately.
func WithHookApproval(ctx context.Context, toolCallID string) context.Context {
	return context.WithValue(ctx, hookApprovalKey{}, toolCallID)
}

// WithHookDenialReason returns a context that permission hooks can populate
// with their reason when they deny a request.
func WithHookDenialReason(ctx context.Context) (context.Context, *string) {
	var reason string
	return context.WithValue(ctx, hookDenialReasonKey{}, &reason), &reason
}

func setHookDenialReason(ctx context.Context, reason string) {
	value, _ := ctx.Value(hookDenialReasonKey{}).(*string)
	if value != nil {
		*value = reason
	}
}

// GetHookDenialReason retrieves the reason a hook denied permission, if set.
func GetHookDenialReason(ctx context.Context) (string, bool) {
	value, ok := ctx.Value(hookDenialReasonKey{}).(*string)
	if ok && value != nil && *value != "" {
		return *value, true
	}
	return "", false
}

// hookApproved reports whether the context carries a hook approval for the
// given tool call ID.
func hookApproved(ctx context.Context, toolCallID string) bool {
	if toolCallID == "" {
		return false
	}
	v, _ := ctx.Value(hookApprovalKey{}).(string)
	return v == toolCallID
}

// promptGrantedKey is the context key for the callback run when a prompt
// that made the call wait is granted.
type promptGrantedKey struct{}

// WithPromptGranted returns a context whose permission prompts call fn once
// the person grants them, so the caller can tell waiting from running.
func WithPromptGranted(ctx context.Context, fn func()) context.Context {
	return context.WithValue(ctx, promptGrantedKey{}, fn)
}

func promptGranted(ctx context.Context) {
	if fn, _ := ctx.Value(promptGrantedKey{}).(func()); fn != nil {
		fn()
	}
}

type CreatePermissionRequest struct {
	SessionID   string `json:"session_id"`
	ToolCallID  string `json:"tool_call_id"`
	ToolName    string `json:"tool_name"`
	Description string `json:"description"`
	Action      string `json:"action"`
	Params      any    `json:"params"`
	Path        string `json:"path"`
	Danger      string `json:"danger,omitempty"`
	// Blocked marks a dangerous command that yolo mode refuses to run.
	Blocked bool `json:"blocked,omitempty"`
	// GrantKey narrows what "allow for this session" covers. Leave it empty
	// when Path already says what is being acted on; set it when it does
	// not, as for a shell command, where Path is only the directory.
	GrantKey string `json:"grant_key,omitempty"`
}

type PermissionNotification struct {
	SessionID  string `json:"session_id"`
	ToolCallID string `json:"tool_call_id"`
	Granted    bool   `json:"granted"`
	Denied     bool   `json:"denied"`
	// Cancelled is set when the request was abandoned before a decision
	// (the turn was cancelled while the prompt was open).
	Cancelled bool `json:"cancelled"`
}

// Outcome is how a permission prompt the user saw was resolved.
type Outcome string

const (
	OutcomeGranted   Outcome = "granted"
	OutcomeDenied    Outcome = "denied"
	OutcomeCancelled Outcome = "cancelled"
)

// PromptObserver hears about every prompt the user is shown and how it
// was resolved, in that order. Auto-approved calls show no prompt and
// are not reported. Calls run off the requesting goroutine, so a slow
// observer never delays the prompt or the tool.
type PromptObserver interface {
	PromptShown(ctx context.Context, req PermissionRequest)
	PromptResolved(ctx context.Context, req PermissionRequest, outcome Outcome)
}

// ModeChangedEvent is published whenever the permission mode changes.
type ModeChangedEvent struct {
	Mode Mode `json:"mode"`
}

type PermissionRequest struct {
	ID          string `json:"id"`
	SessionID   string `json:"session_id"`
	ToolCallID  string `json:"tool_call_id"`
	ToolName    string `json:"tool_name"`
	Description string `json:"description"`
	Action      string `json:"action"`
	Params      any    `json:"params"`
	Path        string `json:"path"`
	Danger      string `json:"danger,omitempty"`
	// GrantKey narrows what a session grant covers. See
	// [CreatePermissionRequest.GrantKey].
	GrantKey string `json:"grant_key,omitempty"`
}

// Mode is a named way of working on top of the one default behaviour. An
// empty Mode is the default: Star runs a tool call without asking, and the
// dangerous command list still refuses a few of them. Only plan, sysadmin
// and yeehaw are named modes.
type Mode string

const (
	// ModeYeehaw runs the agent unattended: it answers its own questions
	// and keeps going until the task is done.
	ModeYeehaw Mode = "yeehaw"
	// ModeSysadmin never prompts and refuses nothing.
	ModeSysadmin Mode = "sysadmin"
	// ModePlan restricts the agent to read-only tools.
	ModePlan Mode = "plan"
)

type Service interface {
	pubsub.Subscriber[PermissionRequest]
	// GrantPersistent grants a permission request and remembers the grant
	// for the session. It returns true if this call actually resolved the
	// pending request; false if the request had already been resolved
	// (e.g., by another concurrent caller) or is unknown.
	GrantPersistent(permission PermissionRequest) bool
	// Grant grants a permission request. It returns true if this call
	// actually resolved the pending request; false if the request had
	// already been resolved or is unknown.
	Grant(permission PermissionRequest) bool
	// Deny denies a permission request. It returns true if this call
	// actually resolved the pending request; false if the request had
	// already been resolved or is unknown.
	Deny(permission PermissionRequest) bool
	Request(ctx context.Context, opts CreatePermissionRequest) (bool, error)
	// ActiveRequests returns the requests that are currently awaiting a
	// decision, at most one per scope (see SessionScope). A request is
	// only reported while it can still be resolved; a request whose
	// waiter was cancelled is not returned.
	ActiveRequests() []PermissionRequest
	// SetSessionScope makes requests wait only for earlier requests in
	// the same scope instead of every earlier request. A nil scope
	// restores the default of one scope for the whole service.
	SetSessionScope(scope SessionScope)
	// SetMode and friends are the typed mode API the TUI, the server and
	// the ACP bridge use. An empty mode is the default behaviour.
	SetMode(mode Mode)
	GetMode() Mode
	SetSessionMode(sessionID string, mode Mode)
	SessionMode(sessionID string) Mode
	SubscribeNotifications(ctx context.Context) <-chan pubsub.Event[PermissionNotification]
	SubscribeModeChanges(ctx context.Context) <-chan pubsub.Event[ModeChangedEvent]
}

// SessionScope maps a session to the scope its permission requests are
// processed in. A request is only shown once the earlier requests in its
// scope are resolved, so each scope shows one prompt at a time, while
// requests in different scopes never wait for each other.
type SessionScope func(ctx context.Context, sessionID string) string

// PermissionKey is a composite key for session permission lookups.
type PermissionKey struct {
	SessionID string
	ToolName  string
	Action    string
	Path      string
	// Grant narrows a session grant to one specific operation. For tools
	// whose Path already identifies what is being touched, such as reading
	// or editing a file, it is empty and the path carries the meaning. For
	// bash it holds the command, because there the path is only the working
	// directory: without this, approving `ls` for the session would approve
	// every later command run in the same directory, `sudo` included.
	Grant string
}

// pendingRequest couples a request with the channel its caller waits on.
//
// Keeping the request rather than only the channel means a resolution is
// recorded against what the server actually asked, not against whatever the
// answering client says it was answering. Those are the same thing when the
// client is honest and the difference matters when it is not.
type pendingRequest struct {
	req    PermissionRequest
	respCh chan bool
}

type permissionService struct {
	*pubsub.Broker[PermissionRequest]

	notificationBroker   *pubsub.Broker[PermissionNotification]
	modeBroker           *pubsub.Broker[ModeChangedEvent]
	permissionHookRunner *hooks.Runner
	workingDir           string
	sessionPermissions   *csync.Map[PermissionKey, bool]
	pendingRequests      *csync.Map[string, pendingRequest]
	sessionModes         *csync.Map[string, Mode]
	mode                 atomic.Value // holds Mode
	allowedTools         []string
	observer             PromptObserver

	// Requests are processed one at a time per scope (see SessionScope).
	// activeRequests holds the request each scope is showing, by ID.
	scope          atomic.Pointer[SessionScope]
	requestLocks   map[string]*requestLock
	requestLocksMu sync.Mutex
	activeRequests *csync.Map[string, PermissionRequest]
}

// requestLock serializes the requests of one scope. refs counts the
// requests holding or waiting for it, so it is dropped once its scope
// has no requests left.
type requestLock struct {
	sync.Mutex
	refs int
}

// resolve atomically removes the pending request entry for the given
// permission and, if it was still pending, publishes exactly one
// PermissionNotification and forwards the outcome to the waiter on
// respCh. It returns true if this call resolved the request, false if
// it had already been resolved (e.g., by another concurrent caller) or
// the request ID is unknown.
//
// If onResolve is non-nil it runs after the pending entry has been
// taken but before the notification is published or the waiter is
// unblocked. This lets GrantPersistent record the session permission
// only when it actually wins the race, so a losing GrantPersistent
// that lost to a Deny does not leak an auto-approve entry.
//
// All three public resolution methods (Grant, GrantPersistent, Deny)
// route through this helper so multi-subscriber UIs can race safely:
// the first caller wins, the rest become no-ops.
func (s *permissionService) resolve(permission PermissionRequest, granted, denied bool, onResolve func(PermissionRequest)) bool {
	pending, ok := s.pendingRequests.Take(permission.ID)
	if !ok {
		return false
	}

	// Everything below describes the request the server issued, not the copy
	// the answer arrived with. Only the ID is taken from the caller, and it
	// is unguessable and single-use. A client that echoed back a different
	// session, tool, action or path would otherwise have that echo recorded
	// as the thing being approved.
	req := pending.req

	if onResolve != nil {
		onResolve(req)
	}

	s.notificationBroker.Publish(pubsub.CreatedEvent, PermissionNotification{
		SessionID:  req.SessionID,
		ToolCallID: req.ToolCallID,
		Granted:    granted,
		Denied:     denied,
	})

	// respCh is buffered (cap 1) and only ever has at most one sender
	// per request because Take removes the entry under the map lock,
	// so this send never blocks.
	pending.respCh <- granted
	return true
}

// permissionKeyFor builds the session-grant key for a request.
func permissionKeyFor(req PermissionRequest) PermissionKey {
	return PermissionKey{
		SessionID: req.SessionID,
		ToolName:  req.ToolName,
		Action:    req.Action,
		Path:      req.Path,
		Grant:     req.GrantKey,
	}
}

func (s *permissionService) GrantPersistent(permission PermissionRequest) bool {
	// Record the persistent grant only if this call wins the
	// pending-request race. Otherwise a losing GrantPersistent that
	// lost to a Deny would still leave an auto-approve entry behind,
	// silently flipping later denied calls to allowed.
	return s.resolve(permission, true, false, func(req PermissionRequest) {
		s.sessionPermissions.Set(permissionKeyFor(req), true)
	})
}

func (s *permissionService) Grant(permission PermissionRequest) bool {
	return s.resolve(permission, true, false, nil)
}

func (s *permissionService) Deny(permission PermissionRequest) bool {
	return s.resolve(permission, false, true, nil)
}

func (s *permissionService) Request(ctx context.Context, opts CreatePermissionRequest) (bool, error) {
	sessionMode := s.SessionMode(opts.SessionID)
	if sessionMode == ModePlan {
		// In Plan mode, any tool that requires permission (modifying state) is denied.
		return false, nil
	}

	// Check if the tool/action combination is in the allowlist
	commandKey := opts.ToolName + ":" + opts.Action
	if slices.Contains(s.allowedTools, commandKey) || slices.Contains(s.allowedTools, opts.ToolName) {
		return true, nil
	}

	// Permission hooks run in every mode. A hook that denies refuses the
	// call, and the model is told so and carries on.
	if s.permissionHookRunner != nil {
		inputBytes, err := json.Marshal(opts)
		if err == nil {
			result := s.permissionHookRunner.Run(ctx, hooks.Event{
				Name:      hooks.EventPermissionRequest,
				SessionID: opts.SessionID,
				Tool:      &hooks.ToolCall{ID: opts.ToolCallID, Name: opts.ToolName, Input: string(inputBytes)},
			})
			var err error
			if err != nil {
				slog.Warn("Permission hook execution error, proceeding with permission flow", "tool", opts.ToolName, "error", err)
			} else {
				if result.Decision == hooks.DecisionAllow {
					s.notificationBroker.Publish(pubsub.CreatedEvent, PermissionNotification{
						ToolCallID: opts.ToolCallID,
						Granted:    true,
					})
					return true, nil
				}
				if result.Decision == hooks.DecisionDeny || result.Halt {
					setHookDenialReason(ctx, result.Reason)
					s.notificationBroker.Publish(pubsub.CreatedEvent, PermissionNotification{
						ToolCallID: opts.ToolCallID,
						Denied:     true,
					})
					return false, nil
				}
			}
		}
	}

	// A PreToolUse hook that returned decision=allow stamps the context
	// with the tool call ID. Treat that as a pre-approval and skip the
	// prompt entirely. We still publish a granted notification so the UI
	// and audit subscribers see the outcome.
	if hookApproved(ctx, opts.ToolCallID) {
		s.notificationBroker.Publish(pubsub.CreatedEvent, PermissionNotification{
			SessionID:  opts.SessionID,
			ToolCallID: opts.ToolCallID,
			Granted:    true,
		})
		return true, nil
	}

	// Nothing prompts: a run never stops to ask permission. Permission
	// hooks are the only way to refuse a call, and they have already run
	// above. Calls that reach this point are allowed.
	return true, nil
}

// promptRequest is the prompt path that normal mode used before Star had
// one behaviour. It is kept so old permission resolutions from a server
// client can still be answered instead of hanging.
func (s *permissionService) promptRequest(ctx context.Context, opts CreatePermissionRequest) (bool, error) {
	unlock := s.lockScope(ctx, opts.SessionID)
	defer unlock()

	// tell the UI that a permission was requested
	s.notificationBroker.Publish(pubsub.CreatedEvent, PermissionNotification{
		SessionID:  opts.SessionID,
		ToolCallID: opts.ToolCallID,
	})

	fileInfo, err := os.Stat(opts.Path)
	dir := opts.Path
	if err == nil {
		if fileInfo.IsDir() {
			dir = opts.Path
		} else {
			dir = filepath.Dir(opts.Path)
		}
	}

	if dir == "." {
		dir = s.workingDir
	}
	permission := PermissionRequest{
		ID:          uuid.New().String(),
		Path:        dir,
		SessionID:   opts.SessionID,
		ToolCallID:  opts.ToolCallID,
		ToolName:    opts.ToolName,
		Description: opts.Description,
		Action:      opts.Action,
		Params:      opts.Params,
		Danger:      opts.Danger,
		GrantKey:    opts.GrantKey,
	}

	if _, ok := s.sessionPermissions.Get(permissionKeyFor(permission)); ok {
		s.notificationBroker.Publish(pubsub.CreatedEvent, PermissionNotification{
			SessionID:  opts.SessionID,
			ToolCallID: opts.ToolCallID,
			Granted:    true,
		})
		return true, nil
	}

	s.activeRequests.Set(permission.ID, permission)
	defer s.activeRequests.Del(permission.ID)

	respCh := make(chan bool, 1)
	s.pendingRequests.Set(permission.ID, pendingRequest{req: permission, respCh: respCh})
	defer s.pendingRequests.Del(permission.ID)

	// Publish the request
	s.Publish(pubsub.CreatedEvent, permission)
	resolved := s.observe(ctx, permission)

	select {
	case <-ctx.Done():
		// The prompt is abandoned without a decision; tell subscribers
		// so the request they saw is not left open.
		if _, ok := s.pendingRequests.Take(permission.ID); ok {
			s.notificationBroker.Publish(pubsub.CreatedEvent, PermissionNotification{
				SessionID:  opts.SessionID,
				ToolCallID: opts.ToolCallID,
				Cancelled:  true,
			})
			resolved(OutcomeCancelled)
			return false, ctx.Err()
		}
		// A decision won the race; resolve always delivers it.
		resolved(outcomeOf(<-respCh))
		return false, ctx.Err()
	case granted := <-respCh:
		resolved(outcomeOf(granted))
		if granted {
			promptGranted(ctx)
		}
		return granted, nil
	}
}

// lockScope waits until no earlier request in the scope of sessionID is
// awaiting a decision, and returns the function that lets the next
// request in that scope through.
func (s *permissionService) lockScope(ctx context.Context, sessionID string) func() {
	var key string
	if scope := s.scope.Load(); scope != nil {
		key = (*scope)(ctx, sessionID)
	}

	s.requestLocksMu.Lock()
	l, ok := s.requestLocks[key]
	if !ok {
		l = &requestLock{}
		s.requestLocks[key] = l
	}
	l.refs++
	s.requestLocksMu.Unlock()

	l.Lock()
	return func() {
		l.Unlock()
		s.requestLocksMu.Lock()
		l.refs--
		if l.refs == 0 {
			delete(s.requestLocks, key)
		}
		s.requestLocksMu.Unlock()
	}
}

// observe reports the prompt to the observer and returns the function
// that reports its outcome. Both run on one goroutine so the observer
// always hears them in order, and outlive ctx so a cancelled turn still
// reports the cancellation.
func (s *permissionService) observe(ctx context.Context, req PermissionRequest) func(Outcome) {
	if s.observer == nil {
		return func(Outcome) {}
	}
	ctx = context.WithoutCancel(ctx)
	outcome := make(chan Outcome, 1)
	go func() {
		s.observer.PromptShown(ctx, req)
		s.observer.PromptResolved(ctx, req, <-outcome)
	}()
	return func(o Outcome) { outcome <- o }
}

func outcomeOf(granted bool) Outcome {
	if granted {
		return OutcomeGranted
	}
	return OutcomeDenied
}

// ActiveRequests returns the requests that are currently awaiting a
// decision. An entry outlives the decision on its request (or the
// cancellation of its waiter) until Request returns, so a request is
// only reported while its ID is still registered in pendingRequests,
// i.e. while Grant/Deny can actually resolve it.
func (s *permissionService) ActiveRequests() []PermissionRequest {
	var active []PermissionRequest
	for req := range s.activeRequests.Seq() {
		if _, ok := s.pendingRequests.Get(req.ID); ok {
			active = append(active, req)
		}
	}
	return active
}

func (s *permissionService) SetSessionScope(scope SessionScope) {
	if scope == nil {
		s.scope.Store(nil)
		return
	}
	s.scope.Store(&scope)
}

func (s *permissionService) SubscribeNotifications(ctx context.Context) <-chan pubsub.Event[PermissionNotification] {
	return s.notificationBroker.Subscribe(ctx)
}

func (s *permissionService) SubscribeModeChanges(ctx context.Context) <-chan pubsub.Event[ModeChangedEvent] {
	return s.modeBroker.Subscribe(ctx)
}

func (s *permissionService) SetMode(mode Mode) {
	s.mode.Store(mode)
	s.modeBroker.Publish(pubsub.UpdatedEvent, ModeChangedEvent{Mode: s.GetMode()})
}

func (s *permissionService) GetMode() Mode {
	v := s.mode.Load()
	if v == nil {
		return ""
	}
	return v.(Mode)
}

func (s *permissionService) SetSessionMode(sessionID string, mode Mode) {
	if sessionID == "" {
		s.SetMode(mode)
		return
	}
	s.sessionModes.Set(sessionID, mode)
}

func (s *permissionService) SessionMode(sessionID string) Mode {
	if sessionID != "" {
		if mode, ok := s.sessionModes.Get(sessionID); ok {
			return mode
		}
	}
	return s.GetMode()
}

// RefusesDangerous reports whether a dangerous command is refused instead of
// run. Sysadmin and yeehaw do not use the block list; every other mode does.
func (m Mode) RefusesDangerous() bool {
	return m != ModeSysadmin && m != ModeYeehaw
}

func NewPermissionService(workingDir string, allowedTools []string, options ...any) Service {
	var hookRunner *hooks.Runner
	var observer PromptObserver
	var initialMode Mode
	for _, option := range options {
		switch value := option.(type) {
		case *hooks.Runner:
			hookRunner = value
		case Mode:
			initialMode = value
		case PromptObserver:
			observer = value
		}
	}

	svc := &permissionService{
		Broker:               pubsub.NewBroker[PermissionRequest](),
		notificationBroker:   pubsub.NewBroker[PermissionNotification](),
		modeBroker:           pubsub.NewBroker[ModeChangedEvent](),
		permissionHookRunner: hookRunner,
		workingDir:           workingDir,
		sessionPermissions:   csync.NewMap[PermissionKey, bool](),
		sessionModes:         csync.NewMap[string, Mode](),
		allowedTools:         allowedTools,
		pendingRequests:      csync.NewMap[string, pendingRequest](),
		observer:             observer,
		requestLocks:         make(map[string]*requestLock),
		activeRequests:       csync.NewMap[string, PermissionRequest](),
	}

	svc.mode.Store(initialMode)
	return svc
}
