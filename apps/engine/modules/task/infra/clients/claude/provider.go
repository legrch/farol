package claude

import (
	"context"
	"sync"
	"time"

	"github.com/legrch/farol/apps/engine/modules/task/app/ports/client"
	"github.com/legrch/farol/apps/engine/modules/task/app/ports/repo"
	"github.com/legrch/farol/apps/engine/modules/task/domain/task"
	"github.com/legrch/farol/apps/engine/modules/task/infra/child"
	processpeer "github.com/legrch/farol/apps/engine/modules/task/infra/peers/process"
)

// ProviderOptions is trusted composition of ONE selected operation. None of
// these values is a request or a positive native grant.
type ProviderOptions struct {
	Selection   Selection
	OperationID string
	// Admit issues the one shell lease of this operation. Only Dispatch calls it.
	Admit   func(context.Context) (processpeer.Lease, error)
	Recheck func(context.Context, Selection) (task.Capabilities, error)
	Clock   func() time.Time
	Output  func(context.Context, task.Reference, string) error
}

// NativeHost composes the deferred provider of one selected operation on the
// turn's route.
type NativeHost interface {
	Provider(Selection, string, repo.SelectedJournal) (client.Provider, error)
}

// checkHost refuses a deferred native host with any prerequisite absent.
func checkHost(refuse func(string) error, prerequisites ...any) error {
	for _, v := range prerequisites {
		if child.Missing(v) {
			return refuse("TASK_RUNTIME_CLAUDE_HOST_UNAVAILABLE")
		}
	}
	return nil
}

// DeferredHost chooses the reservation of the selected route before composing a provider.
type DeferredHost[R any] struct {
	Refusals child.Refusals
	// Reservations is composition's explicit port. Nil selects the durable one of
	// the turn's route.
	Reservations R
	Durable      func(repo.SelectedReservation) (R, error)
	// Prerequisites are the other native prerequisites.
	Prerequisites []any
	// Compose builds the lazy provider once nothing is absent.
	Compose func(Selection, string, R) (client.Provider, error)
}

// Provider selects the reservation, refuses an incomplete host and composes the
// deferred provider, in that order.
func (h DeferredHost[R]) Provider(selected Selection, operation string, route repo.SelectedJournal) (client.Provider, error) {
	reservations, err := chosen(h.Reservations, func() (R, error) { return h.Durable(route) })
	if err != nil {
		return nil, err
	}
	if err := checkHost(h.Refusals.Refuse, append([]any{reservations}, h.Prerequisites...)...); err != nil {
		return nil, err
	}
	provider, err := h.Compose(selected, operation, reservations)
	if err != nil {
		return nil, h.Refusals.Classify(err)
	}
	return provider, nil
}

// chosen keeps the port composition chose, a typed nil included, and builds the
// default only when none was given: an invalid port is not a request for
// another owner.
func chosen[T any](explicit T, build func() (T, error)) (T, error) {
	if any(explicit) == nil {
		return build()
	}
	return explicit, nil
}

// Deferred is one selected operation and what composition holds to run it.
type Deferred struct {
	Selection   Selection
	OperationID string
	// Computer is an already selected process contract. It is validated and
	// never dispatched on.
	Computer *processpeer.Contract
	// Process is the native host that can dispatch. A typed nil holds none.
	Process NativeHost
}

// Selected names the operation's binding and admission scope.
func (d *Deferred) Selected() (task.Binding, task.AdmissionBinding) {
	return d.Selection.Binding, d.Selection.Scope
}

// Check parses the selected invocation.
func (d *Deferred) Check() error {
	_, err := NewSelection(d.Selection)
	return err
}

// Held returns the native host and the preselected contract as composition
// holds them.
func (d *Deferred) Held() (native, contract any) { return d.Process, d.Computer }

// Native composes the provider over the native host.
func (d *Deferred) Native(route repo.SelectedJournal) (client.Provider, error) {
	return d.Process.Provider(d.Selection, d.OperationID, route)
}

// Preselect validates the preselected contract against this operation.
func (d *Deferred) Preselect() error {
	_, err := processpeer.New(d.Computer, processpeer.Selection{OperationID: d.OperationID, RuntimeID: d.Selection.RuntimeID, SessionID: d.Selection.SessionID, ModelID: d.Selection.Binding.Model, AdmissionID: d.Selection.AdmissionID})
	return err
}

// Provider defers the Host of one selected operation until Task has durably
// admitted it. The Task service and Owner remain the lifecycle and intent owner.
// No process, lease or Host exists before admitted dispatch.
type Provider struct {
	mu        sync.Mutex
	selection Selection
	selected  *Selected
	options   ProviderOptions
	attempted bool
	pending   bool
	host      *Host
	failure   error
}

var _ client.Provider = (*Provider)(nil)

// NewProvider is lazy: it neither qualifies nor admits.
func NewProvider(o ProviderOptions) (*Provider, error) {
	if o.Admit == nil || o.Recheck == nil || o.Clock == nil {
		return nil, task.ErrUnavailable
	}
	if !task.ID(o.OperationID) {
		return nil, task.ErrInvalid
	}
	selected, err := NewSelection(o.Selection)
	if err != nil {
		return nil, err
	}
	q := o.Selection
	q.Efforts = append([]EffortMapping(nil), q.Efforts...)
	return &Provider{selection: q, selected: selected, options: o}, nil
}

func (p *Provider) qualify(ctx context.Context, q Selection) (caps task.Capabilities, err error) {
	defer func() {
		if recover() != nil {
			caps, err = task.Capabilities{}, task.ErrUnknown
		}
	}()
	if ctx == nil || ctx.Err() != nil {
		return task.Capabilities{}, task.ErrUnavailable
	}
	q.Efforts = append([]EffortMapping(nil), q.Efforts...)
	caps, err = p.options.Recheck(ctx, q)
	if err != nil {
		return task.Capabilities{}, err
	}
	if ctx.Err() != nil {
		return task.Capabilities{}, task.ErrUnavailable
	}
	// A declaration for an active control cannot enable it in this Host slice.
	return task.Capabilities{Create: caps.Create, Resume: caps.Resume && p.selection.ExactResume}, nil
}
func (p *Provider) Supports(ctx context.Context, b task.Binding) (task.Capabilities, error) {
	if b != p.selection.Binding {
		return task.Capabilities{}, task.ErrIdentity
	}
	p.mu.Lock()
	h, pending, failure := p.host, p.pending, p.failure
	p.mu.Unlock()
	if pending || failure != nil {
		return task.Capabilities{}, task.ErrUnknown
	}
	if h != nil {
		return h.Supports(ctx, b)
	}
	// Capability qualification precedes Task admission and must not Admit a
	// Computer lease. Missing real native qualification remains unavailable.
	return p.qualify(ctx, p.selection)
}
func (p *Provider) selectHost(ctx context.Context, d client.Dispatch) (host *Host, err error) {
	defer func() {
		if recover() != nil {
			host, err = nil, task.ErrUnknown
		}
	}()
	caps, err := p.qualify(ctx, p.selection)
	if err != nil || !caps.Supports(d.Intent.Action) {
		return nil, task.ErrUnavailable
	}
	lease, err := p.options.Admit(ctx)
	if err != nil {
		return nil, err
	}
	if lease.Scope != p.selection.Scope || lease.AuthorityID != p.selection.AdmissionID {
		return nil, task.ErrIdentity
	}
	peer, err := processpeer.Open(lease, processpeer.Selection{OperationID: p.options.OperationID, RuntimeID: p.selection.RuntimeID, SessionID: p.selection.SessionID, ModelID: p.selection.Binding.Model, AdmissionID: p.selection.AdmissionID})
	if err != nil {
		return nil, err
	}
	return NewHost(HostOptions{Selection: p.selection, OperationID: p.options.OperationID, Process: peer, Recheck: p.qualify, Output: p.options.Output, Now: func() uint64 {
		n := p.options.Clock().UnixMilli()
		if n <= 0 || n > 9007199254740991 {
			return 0
		}
		return uint64(n)
	}})
}
func (p *Provider) Dispatch(ctx context.Context, d client.Dispatch, progress func(task.Reference) error) (task.Receipt, error) {
	return p.dispatch(ctx, d, progress, nil)
}
func (p *Provider) DispatchObserved(ctx context.Context, d client.Dispatch, progress func(task.Reference) error, record func(context.Context, task.ExecutionEvent) error) (task.Receipt, error) {
	if record == nil {
		return task.Receipt{State: task.Rejected, Code: "CLAUDE_TASK_INVALID"}, nil
	}
	return p.dispatch(ctx, d, progress, record)
}
func (p *Provider) dispatch(ctx context.Context, d client.Dispatch, progress func(task.Reference) error, record func(context.Context, task.ExecutionEvent) error) (task.Receipt, error) {
	if progress == nil || d.Intent.OperationID != p.options.OperationID {
		return task.Receipt{State: task.Rejected, Code: "CLAUDE_TASK_IDENTITY_MISMATCH"}, nil
	}
	if _, err := p.selected.Build(d); err != nil {
		return task.Receipt{State: task.Rejected, Code: "CLAUDE_TASK_SELECTION_REFUSED"}, nil
	}
	p.mu.Lock()
	if p.pending || p.failure != nil || p.attempted && p.host == nil {
		p.mu.Unlock()
		return task.Receipt{State: task.Uncertain}, task.ErrUnknown
	}
	host := p.host
	if host == nil {
		p.attempted, p.pending = true, true
	}
	p.mu.Unlock()
	if host == nil {
		var err error
		host, err = p.selectHost(ctx, d)
		p.mu.Lock()
		p.host, p.failure, p.pending = host, err, false
		p.mu.Unlock()
		if err != nil || host == nil {
			return task.Receipt{State: task.Uncertain}, task.ErrUnknown
		}
	}
	if record != nil {
		return host.DispatchObserved(ctx, d, progress, record)
	}
	return host.Dispatch(ctx, d, progress)
}
func (p *Provider) Observe(ctx context.Context, b task.Binding, ref task.Reference) (client.Observation, error) {
	p.mu.Lock()
	host, pending, failure := p.host, p.pending, p.failure
	p.mu.Unlock()
	if host == nil || pending || failure != nil {
		return client.Observation{}, task.ErrUnknown
	}
	return host.Observe(ctx, b, ref)
}
