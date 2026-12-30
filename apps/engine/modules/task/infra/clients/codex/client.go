// Package codex owns one selected existing App Server proxy connection. It does
// not start a server, select an account/model, retry, or issue Task admission.
package codex

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/legrch/farol/apps/engine/modules/task/app/ports/client"
	task "github.com/legrch/farol/apps/engine/modules/task/domain/task"
)

type Client struct {
	eventMu         sync.Mutex
	events          *eventRoute
	steer           atomic.Pointer[steerWitness] // transient exact-target completion fence
	ended           task.Reference               // last turn reported completed, under eventMu
	selection       Selection
	followup        FollowupQualification
	interrupt       InterruptQualification
	message         MessageQualification
	measured        bool
	boundary        Boundary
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
// explicitly invoked. Use NativeBoundary for production and an injected pipe
// boundary for hermetic source tests. The current grant checker is mandatory.
func New(o Options) (*Client, error) {
	if !o.Selection.valid() || o.Boundary == nil || o.Now == nil || o.Recheck == nil || (o.Followup != (FollowupQualification{}) && !o.Followup.valid(o.Selection)) || (o.Interrupt != (InterruptQualification{}) && !o.Interrupt.valid(o.Selection)) || (o.Message != (MessageQualification{}) && !o.Message.valid(o.Selection)) ||
		(o.Selection.StopOnly && (o.Followup != (FollowupQualification{}) || o.Message != (MessageQualification{}))) {
		return nil, task.ErrInvalid
	}
	ctx, cancel := context.WithCancel(context.Background())
	return &Client{selection: o.Selection, followup: o.Followup, interrupt: o.Interrupt, message: o.Message, measured: o.Measured, boundary: o.Boundary, now: o.Now, recheck: o.Recheck, dispatchRecheck: o.RecheckDispatch, gate: make(chan struct{}, 1), used: make(map[string][32]byte), closeDone: make(chan struct{}), lifetime: ctx, cancel: cancel}, nil
}

func (c *Client) enter(parent context.Context) (context.Context, func(), error) {
	duration := min(callBudget, c.selection.ExpiresAt.Sub(c.now()))
	if duration <= 0 {
		return nil, nil, task.ErrUnavailable
	}
	ctx, cancel := context.WithTimeout(parent, duration)
	stop := context.AfterFunc(c.lifetime, cancel)
	finish := func() { stop(); cancel() }
	select {
	case c.gate <- struct{}{}:
		if ctx.Err() != nil || c.closed.Load() {
			<-c.gate
			finish()
			return nil, nil, task.ErrUnavailable
		}
		return ctx, func() { <-c.gate; finish() }, nil
	case <-ctx.Done():
		finish()
		return nil, nil, task.ErrUnavailable
	}
}
func (c *Client) guard(ctx context.Context) error {
	now := c.now()
	if ctx.Err() != nil || c.closed.Load() || now.Before(c.selection.GrantedAt) || !now.Before(c.selection.ExpiresAt) {
		return task.ErrUnavailable
	}
	if err := c.recheck(ctx, c.selection.Binding); err != nil {
		return task.ErrIdentity
	}
	if ctx.Err() != nil || c.closed.Load() || !c.now().Before(c.selection.ExpiresAt) {
		return task.ErrUnavailable
	}
	return nil
}
func (c *Client) verify(ctx context.Context) error {
	if err := c.guard(ctx); err != nil {
		return err
	}
	if err := c.boundary.Verify(ctx, c.selection); err != nil {
		return task.ErrIdentity
	}
	return c.guard(ctx)
}
func (c *Client) ensure(ctx context.Context) error {
	c.mu.Lock()
	if c.closed.Load() || ctx.Err() != nil {
		c.mu.Unlock()
		return task.ErrUnavailable
	}
	if conn := c.connection; conn != nil {
		c.mu.Unlock()
		if conn.lost.Load() {
			return task.ErrUnknown
		}
		return nil
	}
	if c.attempted {
		c.mu.Unlock()
		return task.ErrUnavailable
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
		c.launchErr = task.ErrUnknown
	}
	closed := c.closed.Load()
	c.mu.Unlock()
	if closed {
		// Close may already have returned unknown after its bounded wait. The
		// late original still belongs to this lifetime and is cleaned once.
		c.scheduleCleanup()
		return task.ErrUnavailable
	}
	if err != nil || conn == nil || ctx.Err() != nil || c.closed.Load() {
		if conn != nil {
			conn.fail()
		}
		return task.ErrUnavailable
	}
	if err := conn.connect(ctx, c.selection.ExpectedCodexHome); err != nil {
		conn.fail()
		return task.ErrUnavailable
	}
	return c.guard(ctx)
}

func (c *Client) Supports(parent context.Context, b task.Binding) (task.Capabilities, error) {
	ctx, leave, err := c.enter(parent)
	if err != nil {
		return task.Capabilities{}, err
	}
	defer leave()
	if b != c.selection.Binding {
		return task.Capabilities{}, task.ErrIdentity
	}
	if c.blocked {
		return task.Capabilities{}, task.ErrUnknown
	}
	if c.dispatchRecheck == nil || !c.selection.FullShell && !c.selection.StopOnly {
		return task.Capabilities{}, task.ErrUnsupported
	}
	if _, err := c.qualify(ctx); err != nil {
		return task.Capabilities{}, err
	}
	starts := !c.selection.StopOnly
	return task.Capabilities{Create: starts, Continue: c.followup.valid(c.selection), Message: starts, Cancel: c.interrupt.valid(c.selection)}, nil
}

// refused names no lifecycle: nothing ran, and the journal settles a rejected
// receipt only without one.
func refused(code string) task.Receipt {
	return task.Receipt{State: task.Rejected, Code: code}
}
func unknown(ref task.Reference) task.Receipt {
	return task.Receipt{State: task.Uncertain, Code: "CODEX_TASK_OUTCOME_UNKNOWN", Reference: ref, Lifecycle: task.Unknown}
}

func (c *Client) Create(parent context.Context, d client.Dispatch, progress func(task.Reference) error) (task.Receipt, error) {
	ctx, leave, err := c.enter(parent)
	if err != nil {
		return refused("CODEX_TASK_UNAVAILABLE"), nil
	}
	defer leave()
	i := d.Intent
	if i.Action != task.Create || !task.ID(i.OperationID) || !task.ID(i.TaskID) || !task.ID(i.Digest) || i.Binding != c.selection.Binding || i.Expected != (task.Reference{}) || !i.Parent.Valid() || !task.Text(d.Message, 8192) || strings.TrimSpace(d.Message) == "" || progress == nil {
		return refused("CODEX_TASK_INVALID"), nil
	}
	// A delegation of a Chat turn needs no proof to be sent, so this one is
	// refused by name.
	if !c.selection.FullShell || c.selection.StopOnly || !c.sendable(i) {
		return refused("TASK_CONTROL_NOT_QUALIFIED"), nil
	}
	raw, err := json.Marshal(d)
	if err != nil {
		return refused("CODEX_TASK_INVALID"), nil
	}
	fingerprint := sha256.Sum256(raw)
	if old, ok := c.used[i.OperationID]; ok {
		if old != fingerprint {
			return refused("CODEX_OPERATION_CONFLICT"), nil
		}
		return unknown(task.Reference{}), nil
	}
	if c.blocked {
		return unknown(task.Reference{}), nil
	}
	if len(c.used) >= maxOperations {
		return refused("CODEX_OPERATION_CAPACITY"), nil
	}
	// Durable ownership is the outer Task journal. This bounded local fence is
	// additional protection, never persistent admission or permission to replay.
	c.used[i.OperationID] = fingerprint
	if c.dispatchRecheck == nil {
		c.blocked = true
		return unknown(task.Reference{}), nil
	}
	qualified, err := c.qualify(ctx)
	if err != nil {
		return refused("CODEX_SELECTION_UNAVAILABLE"), nil
	}
	if err := c.current(ctx, qualified.epoch); err != nil {
		return refused("CODEX_SELECTION_CHANGED"), nil
	}
	ref := task.Reference{}
	uncertain := func() (task.Receipt, error) { c.blocked = true; return unknown(ref), nil }
	// From a first byte even a malformed/error/lost reply cannot attest no effect.
	m, err := c.mutationRPC(ctx, "thread/start", map[string]any{
		"projectId": i.Binding.ProjectID, "cwd": i.Binding.Writer.Path, "ephemeral": false, "model": i.Binding.Model,
		"sandbox": c.selection.Sandbox, "approvalPolicy": c.selection.ApprovalPolicy, "allowProviderModelFallback": false,
	}, i, qualified)
	if err != nil {
		return c.unanswered(err, i, ref)
	}
	thread, ok := object(m, "thread")
	id, haveID := str(thread, "id")
	sandbox, haveSandbox := object(m, "sandbox")
	if !ok || !haveID || !providerID(id) || !equals(thread, "projectId", i.Binding.ProjectID) || !equals(m, "cwd", i.Binding.Writer.Path) || !equals(m, "model", i.Binding.Model) || !equals(m, "approvalPolicy", c.selection.ApprovalPolicy) || !haveSandbox || !equals(sandbox, "type", c.selection.sandboxKind()) {
		return uncertain()
	}
	ref.ThreadID = id
	// No turn was asked for yet: whatever changed leaves only an empty thread. A
	// thread that could not be stored binds the journal's owner, not this answer.
	if publish(progress, ref) != nil || c.current(ctx, qualified.epoch) != nil {
		return c.unanswered(errNotWritten, i, ref)
	}
	params := c.selection.turnParams(ref.ThreadID, d)
	m, err = c.mutationRPC(ctx, "turn/start", params, i, qualified)
	if err != nil {
		return c.unanswered(err, i, ref)
	}
	turn, ok := object(m, "turn")
	turnID, haveID := str(turn, "id")
	if !ok || !haveID || !providerID(turnID) {
		return uncertain()
	}
	ref.TurnID = turnID
	if err := publish(progress, ref); err != nil {
		return uncertain()
	}
	if err := c.current(ctx, qualified.epoch); err != nil {
		return uncertain()
	}
	return task.Receipt{State: task.Known, Reference: ref, Lifecycle: task.Running}, nil
}

func (s Selection) sandboxKind() string {
	if s.Sandbox == "workspace-write" {
		return "workspaceWrite"
	}
	return "readOnly"
}

// The first turn and every continuation request identical restrictions.
// Writable roots alone would leave both temporary directories writable.
func (s Selection) turnParams(thread string, d client.Dispatch) map[string]any {
	b := s.Binding
	policy := map[string]any{"type": s.sandboxKind(), "networkAccess": false}
	if s.Sandbox == "workspace-write" {
		policy["writableRoots"] = []string{b.Writer.Path}
		policy["excludeTmpdirEnvVar"] = true
		policy["excludeSlashTmp"] = true
	}
	params := map[string]any{
		"threadId": thread, "input": []any{map[string]any{"type": "text", "text": d.Message}},
		"cwd": b.Writer.Path, "model": b.Model, "approvalPolicy": s.ApprovalPolicy, "sandboxPolicy": policy,
	}
	if b.Effort != "" {
		params["effort"] = b.Effort
	}
	nameMessage(params, d.Intent)
	return params
}

// The same producer can be injected into the Task Provider port without a
// second dispatch/journal owner.
func (c *Client) Dispatch(ctx context.Context, d client.Dispatch, progress func(task.Reference) error) (task.Receipt, error) {
	switch d.Intent.Action {
	case task.Create:
		return c.Create(ctx, d, progress)
	case task.Continue:
		return c.Continue(ctx, d, progress)
	case task.Message:
		return c.Message(ctx, d, progress)
	case task.Cancel:
		return c.Cancel(ctx, d, progress)
	}
	return refused("TASK_CONTROL_NOT_QUALIFIED"), task.ErrUnsupported
}
func publish(callback func(task.Reference) error, ref task.Reference) (err error) {
	defer func() {
		if recover() != nil {
			err = task.ErrUnknown
		}
	}()
	return callback(ref)
}

type Options struct {
	Selection Selection
	// Zero leaves Continue unsupported. A nonzero value must match Selection.
	Followup FollowupQualification
	// Zero leaves Cancel unsupported. A nonzero value must match Selection.
	Interrupt InterruptQualification
	// Zero refuses create and follow-up of a handed off task, and nothing else. A
	// nonzero value must match Selection.
	Message MessageQualification
	// Measured is AuthoritySnapshot's.
	Measured bool
	Boundary Boundary
	Now      func() time.Time
	// Recheck must use the owning current grant and selected route/config/host
	// generations, not only Selection.ExpiresAt or the model policy digest.
	Recheck func(context.Context, task.Binding) error
	// RecheckDispatch is immutable trusted Root wiring for mutation effects.
	// It must verify the original Task/journal intent and actual current Parent
	// through the selected owner, without IO inside the owner's gate callback.
	// Called after qualification and transport write-lock acquisition, before
	// the first byte of each thread/start, turn/start, turn/steer or turn/interrupt.
	// Nil keeps only reads:
	// Supports advertises no effects and mutations become sticky unknown.
	RecheckDispatch func(context.Context, task.Intent) error
}

const maxMessageBytes = 8 * 1024 * 1024
const maxPages = 32
const pageSize = 100
const maxOperations = 8192
const maxResultBytes = 65536
const callBudget = 20 * time.Second

var _ client.ProfileClient = (*Client)(nil)
