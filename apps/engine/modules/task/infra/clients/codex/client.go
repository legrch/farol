// Package codex owns one selected existing App Server proxy connection. It does
// not start a server, select an account/model, retry, or issue Task admission.
package codex

import (
	"context"
	"sync"
	"sync/atomic"
	"time"

	clientport "github.com/legrch/farol/apps/engine/modules/task/app/ports/client"
	"github.com/legrch/farol/apps/engine/modules/task/domain"
	"github.com/legrch/farol/apps/engine/modules/task/domain/task"
	boundaryclient "github.com/legrch/farol/apps/engine/modules/task/infra/clients/boundary"
	selectionclient "github.com/legrch/farol/apps/engine/modules/task/infra/clients/selection"
)

type Client struct {
	eventMu         sync.Mutex
	events          *eventRoute
	steer           atomic.Pointer[steerWitness] // transient exact-target completion fence
	ended           task.Reference               // last turn reported completed, under eventMu
	selection       selectionclient.Selection
	followup        selectionclient.FollowupQualification
	interrupt       selectionclient.InterruptQualification
	message         selectionclient.MessageQualification
	measured        bool
	boundary        boundaryclient.Boundary
	now             func() time.Time
	recheck         func(context.Context, task.Binding) error
	dispatchRecheck func(context.Context, task.Intent) error
	gate            chan struct{}
	used            map[string][32]byte
	blocked         bool // mutation uncertainty fences all later mutations in this lifetime
	attempted       bool
	mu              sync.Mutex
	connection      *proxy
	launching       bool
	launchErr       error
	closeStarted    bool
	cleanupStarted  bool
	closeDone       chan struct{}
	closeErr        error
	closeCtx        context.Context
	closeCancel     context.CancelFunc
	closed          atomic.Bool
	lifetime        context.Context
	cancel          context.CancelFunc
}

// New is lazy: it does not inspect a host, socket or provider until a method is
// explicitly invoked. Use NativeBoundaries for production and an injected pipe
// boundary for hermetic source tests. The current grant checker is mandatory.
func New(o Options) (*Client, error) {
	if !selectionclient.Valid(o.Selection) || o.Boundary == nil || o.Now == nil || o.Recheck == nil || (o.Followup != (selectionclient.FollowupQualification{}) && !selectionclient.ValidFollowup(o.Followup, o.Selection)) || (o.Interrupt != (selectionclient.InterruptQualification{}) && !selectionclient.ValidInterrupt(o.Interrupt, o.Selection)) || (o.Message != (selectionclient.MessageQualification{}) && !selectionclient.ValidMessage(o.Message, o.Selection)) ||
		(o.Selection.StopOnly && (o.Followup != (selectionclient.FollowupQualification{}) || o.Message != (selectionclient.MessageQualification{}))) {
		return nil, domain.ErrInvalid
	}
	ctx, cancel := context.WithCancel(context.Background())
	return &Client{
		selection:       o.Selection,
		followup:        o.Followup,
		interrupt:       o.Interrupt,
		message:         o.Message,
		measured:        o.Measured,
		boundary:        o.Boundary,
		now:             o.Now,
		recheck:         o.Recheck,
		dispatchRecheck: o.RecheckDispatch,
		gate:            make(chan struct{}, 1),
		used:            make(map[string][32]byte),
		closeDone:       make(chan struct{}),
		lifetime:        ctx,
		cancel:          cancel,
	}, nil
}

func (c *Client) enter(parent context.Context) (context.Context, func(), error) {
	duration := min(callBudget, c.selection.ExpiresAt.Sub(c.now()))
	if duration <= 0 {
		return nil, nil, domain.ErrUnavailable
	}
	ctx, cancel := context.WithTimeout(parent, duration)
	stop := context.AfterFunc(c.lifetime, cancel)
	finish := func() { stop(); cancel() }
	select {
	case c.gate <- struct{}{}:
		if ctx.Err() != nil || c.closed.Load() {
			<-c.gate
			finish()
			return nil, nil, domain.ErrUnavailable
		}
		return ctx, func() { <-c.gate; finish() }, nil
	case <-ctx.Done():
		finish()
		return nil, nil, domain.ErrUnavailable
	}
}
func (c *Client) guard(ctx context.Context) error {
	now := c.now()
	if ctx.Err() != nil || c.closed.Load() || now.Before(c.selection.GrantedAt) || !now.Before(c.selection.ExpiresAt) {
		return domain.ErrUnavailable
	}
	if err := c.recheck(ctx, c.selection.Binding); err != nil {
		return domain.ErrIdentity
	}
	if ctx.Err() != nil || c.closed.Load() || !c.now().Before(c.selection.ExpiresAt) {
		return domain.ErrUnavailable
	}
	return nil
}
func (c *Client) verify(ctx context.Context) error {
	if err := c.guard(ctx); err != nil {
		return err
	}
	if err := c.boundary.Verify(ctx, c.selection); err != nil {
		return domain.ErrIdentity
	}
	return c.guard(ctx)
}
func (c *Client) ensure(ctx context.Context) error {
	c.mu.Lock()
	if c.closed.Load() || ctx.Err() != nil {
		c.mu.Unlock()
		return domain.ErrUnavailable
	}
	if conn := c.connection; conn != nil {
		c.mu.Unlock()
		if conn.lost.Load() {
			return domain.ErrUnknown
		}
		return nil
	}
	if c.attempted {
		c.mu.Unlock()
		return domain.ErrUnavailable
	}
	c.attempted = true
	c.launching = true
	c.mu.Unlock()
	p, err := c.boundary.Launch(ctx, c.selection)
	var conn *proxy
	if p != nil {
		conn = newProxy(&clientProcess{Process: p})
		conn.notification, conn.stopOnly = c.notification, c.selection.StopOnly
	}
	c.mu.Lock()
	c.connection = conn
	c.launching = false
	if err != nil || p == nil {
		// A failed launch supplies no complete child/exit proof. Keep the
		// original attempt terminal, including a child returned with an error.
		c.launchErr = domain.ErrUnknown
	}
	closed := c.closed.Load()
	c.mu.Unlock()
	if closed {
		// Close may already have returned unknown after its bounded wait. The
		// late original still belongs to this lifetime and is cleaned once.
		c.scheduleCleanup()
		return domain.ErrUnavailable
	}
	if err != nil || conn == nil || ctx.Err() != nil || c.closed.Load() {
		if conn != nil {
			conn.fail()
		}
		return domain.ErrUnavailable
	}
	if err := conn.connect(ctx, c.selection.ExpectedCodexHome); err != nil {
		conn.fail()
		return domain.ErrUnavailable
	}
	return c.guard(ctx)
}

// refused names no lifecycle: nothing ran, and the journal settles a rejected
// receipt only without one.
func refused(code string) task.Receipt {
	return task.Receipt{
		State: task.Rejected,
		Code:  code,
	}
}
func unknown(ref task.Reference) task.Receipt {
	return task.Receipt{
		State:     task.Uncertain,
		Code:      "CODEX_TASK_OUTCOME_UNKNOWN",
		Reference: ref,
		Lifecycle: task.Unknown,
	}
}

func sandboxKind(s selectionclient.Selection) string {
	if s.Sandbox == "workspace-write" {
		return "workspaceWrite"
	}
	return "readOnly"
}

// The first turn and every continuation request identical restrictions.
// Writable roots alone would leave both temporary directories writable.
func turnParameters(s selectionclient.Selection, thread string, d clientport.Dispatch) map[string]any {
	b := s.Binding
	policy := map[string]any{
		"type":          sandboxKind(s),
		"networkAccess": false,
	}
	if s.Sandbox == "workspace-write" {
		policy["writableRoots"] = []string{b.Writer.Path}
		policy["excludeTmpdirEnvVar"] = true
		policy["excludeSlashTmp"] = true
	}
	params := map[string]any{
		"threadId": thread,
		"input": []any{map[string]any{
			"type": "text",
			"text": d.Message,
		}},
		"cwd":            b.Writer.Path,
		"model":          b.Model,
		"approvalPolicy": s.ApprovalPolicy,
		"sandboxPolicy":  policy,
	}
	if b.Effort != "" {
		params["effort"] = b.Effort
	}
	nameMessage(params, d.Intent)
	return params
}

func publish(callback func(task.Reference) error, ref task.Reference) (err error) {
	defer func() {
		if recover() != nil {
			err = domain.ErrUnknown
		}
	}()
	return callback(ref)
}

type Options struct {
	Selection selectionclient.Selection
	// Zero leaves Continue unsupported. A nonzero value must match Selection.
	Followup selectionclient.FollowupQualification
	// Zero leaves Cancel unsupported. A nonzero value must match Selection.
	Interrupt selectionclient.InterruptQualification
	// Zero refuses create and follow-up of a handed off task, and nothing else. A
	// nonzero value must match Selection.
	Message selectionclient.MessageQualification
	// Measured is AuthoritySnapshot's.
	Measured bool
	Boundary boundaryclient.Boundary
	Now      func() time.Time
	// Recheck must use the owning current grant and selected route/config/host
	// generations, not only Selection.ExpiresAt or the model policy digest.
	Recheck func(context.Context, task.Binding) error
	// RecheckDispatch is immutable trusted Root wiring for mutation effects.
	// It must verify the original Task/journal intent and actual current Parent
	// through the selected owner, without IO inside the owner's gate callback.
	// Called after qualification and transport write-lock acquisition, before
	// the first byte of each thread/start, thread/resume, turn/start, turn/steer or turn/interrupt.
	// Nil keeps only reads:
	// Supports advertises no effects and mutations become sticky unknown.
	RecheckDispatch func(context.Context, task.Intent) error
}

const maxOperations = 8192
const maxResultBytes = 65536
const callBudget = 20 * time.Second

var _ clientport.ProfileClient = (*Client)(nil)
