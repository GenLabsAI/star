package agent

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"sync"
	"time"

	"golang.org/x/sync/errgroup"

	"github.com/charmbracelet/crush/internal/agent/prompt"
	"github.com/charmbracelet/crush/internal/changes"
	"github.com/charmbracelet/crush/internal/config"
	"github.com/charmbracelet/crush/internal/review"
	"github.com/charmbracelet/crush/internal/verify"
)

// ReviewSubAgent is the built-in read-only agent a review runs on. It is a
// subagent in the same sense as the task agent: it may read the codebase,
// it may not change it.
const ReviewSubAgent = config.AgentReview

// ReviewRun is one review in flight. The child session is created before
// the run starts, so the UI can subscribe to its message stream first and
// show findings as the agent prints them.
type ReviewRun interface {
	// SessionID is the child session whose assistant messages carry the
	// live findings.
	SessionID() string
	// Run starts the agent turn and blocks until it ends, returning the
	// final assistant text.
	Run() (string, error)
	// Cancel stops the run without touching any other session.
	Cancel()
}

// Reviewer is the optional half of a coordinator that can run reviews. It
// is kept out of [Coordinator] so a coordinator fake in a test needs no
// review support to satisfy the interface; callers assert for it.
type Reviewer interface {
	StartReview(ctx context.Context, parentSessionID string, kind review.Kind) (ReviewRun, error)
}

// ErrReviewBusy means a review is already running for the session. Reviews
// are serialised per session so a second press cannot stack two agents
// over the same tree.
var ErrReviewBusy = errors.New("a review is already running")

// ErrNothingToReview means the working tree has no changes.
var ErrNothingToReview = errors.New("nothing to review: the working tree has no changes")

// StartReview prepares the read-only reviewer and its child session, then
// returns a handle. The caller runs it after it has subscribed to the child
// session's events. Nothing is sent to a model until Run is called.
func (c *coordinator) StartReview(ctx context.Context, parentSessionID string, kind review.Kind) (ReviewRun, error) {
	if !kind.Valid() {
		return nil, fmt.Errorf("unknown review kind %q", kind)
	}
	if parentSessionID == "" {
		return nil, ErrSessionMissing
	}
	if !c.claimReview(parentSessionID) {
		return nil, ErrReviewBusy
	}

	in, err := c.reviewInput(ctx, kind)
	if err != nil {
		c.releaseReview(parentSessionID)
		return nil, err
	}
	agent, err := c.reviewAgent(ctx)
	if err != nil {
		c.releaseReview(parentSessionID)
		return nil, err
	}

	title := "Review changes"
	if kind == review.Security {
		title = "Security review"
	}
	childID := c.sessions.CreateAgentToolSessionID("review", fmt.Sprintf("%s-%d", parentSessionID, time.Now().UnixNano()))
	child, err := c.sessions.CreateTaskSession(ctx, childID, parentSessionID, title)
	if err != nil {
		c.releaseReview(parentSessionID)
		return nil, fmt.Errorf("create review session: %w", err)
	}

	call, err := c.subAgentCall(agent, child.ID, review.Brief(in))
	if err != nil {
		c.releaseReview(parentSessionID)
		return nil, err
	}

	runCtx, cancel := context.WithCancel(ctx)
	return &reviewRun{
		coord:     c,
		parent:    parentSessionID,
		child:     child.ID,
		agent:     agent,
		call:      call,
		ctx:       runCtx,
		cancel:    cancel,
		release:   sync.OnceFunc(func() { c.releaseReview(parentSessionID) }),
		kind:      kind,
		startedAt: time.Now(),
	}, nil
}

type reviewRun struct {
	coord  *coordinator
	parent string
	child  string
	agent  SessionAgent
	call   SessionAgentCall
	ctx    context.Context
	cancel context.CancelFunc

	release   func()
	kind      review.Kind
	startedAt time.Time
}

func (r *reviewRun) SessionID() string { return r.child }

func (r *reviewRun) Cancel() {
	r.cancel()
	// If Run was never called, nothing else releases the slot.
	r.release()
}

func (r *reviewRun) Run() (string, error) {
	defer r.release()
	defer r.cancel()

	done := r.coord.trackSubSession(r.child)
	result, err := r.agent.Run(r.ctx, r.call)
	done()
	r.coord.askToSignInAgain(err, r.call.Model)

	if ctxErr := r.ctx.Err(); ctxErr != nil {
		return "", ctxErr
	}
	if err != nil {
		return "", fmt.Errorf("review failed: %w", err)
	}
	if result == nil {
		return "", nil
	}
	return subAgentResponse(subAgentTurn{result: result}).Content, nil
}

// claimReview reserves the session's review slot.
func (c *coordinator) claimReview(sessionID string) bool {
	c.reviewMu.Lock()
	defer c.reviewMu.Unlock()
	if c.reviewing == nil {
		c.reviewing = map[string]bool{}
	}
	if c.reviewing[sessionID] {
		return false
	}
	c.reviewing[sessionID] = true
	return true
}

func (c *coordinator) releaseReview(sessionID string) {
	c.reviewMu.Lock()
	defer c.reviewMu.Unlock()
	delete(c.reviewing, sessionID)
}

// reviewInput collects what the brief is built from. Git failures are not
// fatal: a review of an untracked file is still worth running, and the
// brief says plainly what it could not see.
func (c *coordinator) reviewInput(ctx context.Context, kind review.Kind) (review.Input, error) {
	in := review.Input{Kind: kind}
	dir := c.cfg.WorkingDir()
	if summary, err := changes.Collect(ctx, dir); err == nil {
		in.Root = summary.Root
		in.Branch = summary.Branch
		in.Files = summary.Files
	}
	diff, diffErr := changes.Diff(ctx, dir)
	if diffErr == nil {
		in.Diff = string(diff)
	}
	if in.Diff == "" && len(in.Files) == 0 {
		return in, ErrNothingToReview
	}
	if len(in.Diff) > review.MaxDiffBytes {
		return in, &review.TooLargeError{Size: len(in.Diff), Limit: review.MaxDiffBytes}
	}
	if dataDir := c.cfg.Config().Options.DataDirectory; dataDir != "" {
		if result, err := verify.Latest(dataDir); err == nil && result != nil {
			in.Verify = describeVerify(result)
		}
	}
	return in, nil
}

// describeVerify is the one line of evidence the brief carries: the
// verdict and which steps produced it.
func describeVerify(result *verify.Result) string {
	if result == nil {
		return ""
	}
	kinds := make([]string, 0, len(result.Steps))
	for _, step := range result.Steps {
		kinds = append(kinds, step.Kind)
	}
	if len(kinds) == 0 {
		return result.Verdict
	}
	return fmt.Sprintf("%s (%s)", result.Verdict, strings.Join(kinds, ", "))
}

// reviewAgent builds the read-only review subagent for one run. It is
// rebuilt per review so the tool list and system prompt follow config
// changes without a restart.
func (c *coordinator) reviewAgent(ctx context.Context) (SessionAgent, error) {
	agentCfg, ok := c.cfg.Config().Agents[ReviewSubAgent]
	if !ok {
		return nil, errors.New("review agent not configured")
	}
	systemPrompt, err := c.newPrompt("review",
		prompt.WithWorkingDir(c.cfg.WorkingDir()),
		prompt.WithCanWrite(false),
		prompt.WithToolNames(c.effectiveToolNames(agentCfg, true)),
	)
	if err != nil {
		return nil, err
	}
	// The review agent belongs to no session yet; give it a readiness group
	// of its own so building it never races the coordinator's Wait.
	var ready errgroup.Group
	agent, err := c.buildAgentWithModels(ctx, &ready, systemPrompt, agentCfg, true, nil)
	if err != nil {
		return nil, err
	}
	if err := ready.Wait(); err != nil {
		return nil, err
	}
	return agent, nil
}
