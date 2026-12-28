package process

import (
	"context"
	"strconv"

	"github.com/legrch/farol/apps/engine/modules/computer/app/port"
	"github.com/legrch/farol/apps/engine/modules/computer/app/ports/capability"
	"github.com/legrch/farol/apps/engine/modules/computer/app/ports/repo"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/authority"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/ledger"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/mutation"
)

// ReadLease is one admitted READ lease on a live slot with its immutable
// read scope. Its WithSnapshot already enters the current connector's host
// guard through the lease's existing owner; a second nested host guard would
// deadlock.
type ReadLease struct {
	Execution
	scope ConnectorReadScope
}

// ConnectorScope is the lease's immutable read scope.
func (l *ReadLease) ConnectorScope() ConnectorReadScope { return l.scope }

var _ ConnectorObservationAuthority = (*ReadLease)(nil)

// LeaseQuery admits one READ lease on the live slot.
type LeaseQuery struct{ Slot capability.Slot }

// LeaseResult is the admitted READ lease.
type LeaseResult struct{ Lease *ReadLease }

// Lease admits one READ lease on the slot's route.
func (c *Connector) Lease(ctx context.Context, query LeaseQuery) (*LeaseResult, error) {
	if !c.slot(query.Slot) || ctx == nil || ctx.Err() != nil {
		return nil, refuse("PROCESS_UNAVAILABLE")
	}
	generation, err := strconv.ParseUint(query.Slot.Publication().Generation, 10, 64)
	if err != nil || generation > 9007199254740991 {
		return nil, refuse("PROCESS_INPUT_INVALID")
	}
	lease, err := query.Slot.Admit(ctx, authority.Read)
	if err != nil {
		return nil, err
	}
	return &LeaseResult{Lease: &ReadLease{Execution: lease, scope: ConnectorReadScope{
		Host: query.Slot.Host(), OwnerID: c.d.OwnerID, ComputerID: c.d.ComputerID, ComputerGeneration: generation}}}, nil
}

// ReadQuery reads one connector process's output window.
type ReadQuery struct {
	Slot        capability.Slot
	OperationID string
	Request     OutputCommand
}

// ReadResult is one output window.
type ReadResult struct{ Response *OutputResult }

// Window is the read output window; an absent result has none.
func (r *ReadResult) Window() *OutputResult {
	if r == nil {
		return nil
	}
	return r.Response
}

// Read observes the original attempt through a fresh READ lease, or the
// stored original result when this root holds no record of the operation.
func (c *Connector) Read(ctx context.Context, query ReadQuery) (*ReadResult, error) {
	if !c.valid(query.OperationID) {
		return nil, refuse("PROCESS_INPUT_INVALID")
	}
	leased, err := c.Lease(ctx, LeaseQuery{Slot: query.Slot})
	if err != nil {
		return nil, err
	}
	operation := query.OperationID
	var retained *Attempt
	var service *Service
	var workspace ObservationWorkspace
	var kept *released
	var facts TerminalResult
	stored := false
	c.d.Ledger.With(func(held repo.LedgerHeld[*Attempt]) {
		attempt, exists := original(held, operation)
		switch {
		case !exists:
			stored = true
		case attempt == nil:
			err = refuse("PROCESS_HANDLE_MISMATCH")
		case held.Entry(operation).Phase == ledger.Pending || attempt.cancelUnknown || attempt.collectionErr != nil:
			err = uncertain()
		default:
			retained, service, workspace = attempt, attempt.service, attempt.workspace
			if kept = attempt.released; kept != nil {
				facts = *attempt.result
			}
		}
	})
	if stored {
		return c.Cold(ctx, ColdQuery{Lease: leased.Lease, OperationID: operation, Request: query.Request})
	}
	if err != nil {
		return nil, err
	}
	if kept != nil {
		return c.stored(ctx, leased.Lease, operation, retained, *kept, facts, workspace, query.Request)
	}
	if service == nil || workspace == nil {
		return nil, refuse("PROCESS_UNAVAILABLE")
	}
	observer, err := NewConnectorObserver(service, &guard{ReadLease: leased.Lease, c: c, operation: operation, original: retained}, workspace)
	if err != nil {
		return nil, engine(err)
	}
	return observed(observer.Read(ctx, query.Request))
}

// ColdQuery reads the stored original result of an operation this root
// holds no record of, through an already admitted READ lease.
type ColdQuery struct {
	Lease       *ReadLease
	OperationID string
	Request     OutputCommand
}

// Cold looks up a stored result. It belongs only to an already admitted
// qualified root lifetime whose original operation is absent. No disk result
// can clear a retained owner, claim a new operation, renew its execution,
// settle retirement, or reconstruct a child. The fixed original seal selects
// the physical workspace; a request supplies no roots or callbacks.
func (c *Connector) Cold(ctx context.Context, query ColdQuery) (*ReadResult, error) {
	request := query.Request
	if !c.ready() || query.Lease == nil || ctx == nil || c.d.Observe == nil ||
		!c.valid(query.OperationID) || !c.valid(request.Handle) || request.StdoutOffset > MaximumOutput || request.StderrOffset > MaximumOutput {
		return nil, refuse("PROCESS_INPUT_INVALID")
	}
	if c.d.Results == nil {
		return nil, refuse("PROCESS_HANDLE_MISMATCH")
	}
	operation := query.OperationID
	current := &guard{ReadLease: query.Lease, c: c, operation: operation}
	// Gate internal journal IO by the current authenticated READ lifetime.
	// Full original-path and fresh physical authority checks follow the sealed
	// load, before any output or retained metadata may leave the root.
	if err := current.check(ctx); err != nil {
		return nil, err
	}
	scope := query.Lease.ConnectorScope()
	identity := mutation.Identity{Scope: mutation.ScopeConnector, OperationID: operation,
		OwnerID: scope.OwnerID, ProfileID: scope.Host.ProfileID, ComputerID: scope.ComputerID}
	result, err := c.d.Results.LoadProcessTerminal(ctx, identity)
	if currentErr := current.check(ctx); currentErr != nil {
		return nil, currentErr
	}
	if err != nil {
		return nil, uncertain()
	}
	if result == nil {
		return nil, refuse("PROCESS_RESULT_UNAVAILABLE")
	}
	if !ValidTerminalResult(*result) || result.Intent.OperationID != operation ||
		result.Scope.OwnerID != identity.OwnerID || result.Scope.Host.ProfileID != identity.ProfileID || result.Scope.ComputerID != identity.ComputerID {
		return nil, uncertain()
	}
	workspace, err := c.d.Observe(result.Intent.Seal)
	if err != nil || workspace == nil {
		return nil, refuse("PROCESS_UNAVAILABLE")
	}
	reader, err := NewRetainedObserver(*result, current, workspace, c.d.Clock)
	if err != nil {
		return nil, err
	}
	return observed(reader.Read(ctx, request))
}

// observed maps one engine read as the process contract does. Facts that do not
// allow the state they are answered with are an unknown outcome.
func observed(out *OutputResult, err error) (*ReadResult, error) {
	if err != nil {
		return nil, engine(err)
	}
	if out == nil {
		return nil, &Failure{Code: "PROCESS_OBSERVATION_UNKNOWN", Unknown: true}
	}
	if !out.Observation.Consistent(out.State) {
		return nil, uncertain()
	}
	return &ReadResult{Response: out}, nil
}

// guard reconciles the append-only operation ledger INSIDE the READ lease's
// snapshots, without nesting another host gate. Any original owner beats
// cold disk bytes; a live read also observes publication uncertainty raised
// during its IO.
type guard struct {
	*ReadLease
	c         *Connector
	operation string
	original  *Attempt
}

// current runs with the ledger Gate held. Only the original, still-running
// publication has a wait witness. A finished attempt without its ACK stays
// unknown.
func (g *guard) current(held repo.LedgerHeld[*Attempt]) (<-chan struct{}, error) {
	attempt, exists := original(held, g.operation)
	entry := held.Entry(g.operation)
	p := g.original
	// A record that left memory during the read was published and settled.
	if p == nil && exists || p != nil && !entry.Rested && (attempt != p || entry.Phase == ledger.Pending || p.cancelUnknown || p.collectionErr != nil) {
		return nil, uncertain()
	}
	if p != nil && p.publishAttempted && p.publication == "" {
		if p.capturing && p.publicationDone != nil {
			return p.publicationDone, nil
		}
		return nil, uncertain()
	}
	return nil, nil
}

func (g *guard) WithSnapshot(ctx context.Context, participant string, inspect func(port.AccessSnapshot) error) error {
	for {
		var fence error
		var pending <-chan struct{}
		err := g.ReadLease.WithSnapshot(ctx, participant, func(snapshot port.AccessSnapshot) error {
			var err error
			g.c.d.Ledger.With(func(held repo.LedgerHeld[*Attempt]) {
				pending, fence = g.current(held)
				switch {
				case fence != nil:
					err = fence
				case pending != nil:
					err = refuse("PROCESS_PUBLICATION_PENDING")
				default:
					// inspect is value-only. Serialize it with the publication
					// transition; it runs exactly once, never replayed after
					// waiting.
					err = inspect(snapshot)
				}
			})
			return err
		})
		// Preserve the ledger classification across the execution adapter.
		if fence != nil {
			return fence
		}
		if pending == nil {
			return err
		}
		if err := g.wait(ctx, pending); err != nil {
			return err
		}
		// Re-enter the SAME admitted lease after releasing all gates to wait.
		// This checks withdrawal and expiry without renewing authority or IO.
	}
}

func (g *guard) wait(ctx context.Context, done <-chan struct{}) error {
	remaining := g.Deadline().Sub(g.c.d.Clock.Now())
	if remaining <= 0 {
		return authority.Fail("AUTHORITY_EXPIRED", "task-grant")
	}
	timer, stop := g.c.d.Timers.Timer(remaining)
	defer stop()
	select {
	case <-ctx.Done():
		return refuse("PROCESS_CANCELLED")
	case <-timer:
		return authority.Fail("AUTHORITY_EXPIRED", "task-grant")
	case <-done:
		return nil
	}
}

func (g *guard) check(ctx context.Context) error {
	called := 0
	err := g.WithSnapshot(ctx, g.Binding().ParticipantID, func(port.AccessSnapshot) error { called++; return nil })
	if err != nil {
		return err
	}
	if called != 1 {
		return refuse("PROCESS_UNAVAILABLE")
	}
	return nil
}

// ObserverQuery selects the later READ lifetime one observer reads the
// original operation under.
type ObserverQuery struct {
	Current   ObservationAuthority
	Workspace ObservationWorkspace
}

// ObserverResult is the bound observer.
type ObserverResult struct{ Observer *Observer }

// Observer binds that lifetime to this service's original operation, as
// NewObserver does.
func (s *Service) Observer(_ context.Context, q ObserverQuery) (*ObserverResult, error) {
	observer, err := NewObserver(s, q.Current, q.Workspace)
	if err != nil {
		return nil, err
	}
	return &ObserverResult{Observer: observer}, nil
}

// ConnectorObserverQuery selects the later connector READ lifetime.
type ConnectorObserverQuery struct {
	Current   ConnectorObservationAuthority
	Workspace ObservationWorkspace
}

// ConnectorObserverResult is the bound observer.
type ConnectorObserverResult struct{ Observer *Observer }

// ConnectorObserver binds that lifetime to this service's retained connector
// child, as NewConnectorObserver does.
func (s *Service) ConnectorObserver(_ context.Context, q ConnectorObserverQuery) (*ConnectorObserverResult, error) {
	observer, err := NewConnectorObserver(s, q.Current, q.Workspace)
	if err != nil {
		return nil, err
	}
	return &ConnectorObserverResult{Observer: observer}, nil
}

// ObserveOver observes the physical workspace of one original seal through the
// native observer open builds over that workspace's identity.
func ObserveOver[W ObservationWorkspace](open func(ObservedWorkspace) (W, error)) func(Seal) (ObservationWorkspace, error) {
	return func(seal Seal) (ObservationWorkspace, error) {
		return open(ObservedWorkspace{WorkspaceID: seal.WorkspaceID, Root: seal.Root, RootIdentity: seal.RootIdentity})
	}
}
