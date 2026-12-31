package mutation

import (
	"context"
	"strings"

	"github.com/legrch/farol/apps/engine/modules/computer/app/port"
	"github.com/legrch/farol/apps/engine/modules/computer/app/ports/capability"
	"github.com/legrch/farol/apps/engine/modules/computer/app/ports/repo"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/authority"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/ledger"
	state "github.com/legrch/farol/apps/engine/modules/computer/domain/mutation"
)

// ObserveQuery reads one connector mutation's result.
type ObserveQuery struct {
	OperationID string
	Request     ConnectorObservation
}

// ObserveResult is the attempt's retained or stored result.
type ObserveResult struct{ Response *state.ConnectorOutcome }

// Observe discloses the original attempt's retained result, or the stored
// result when this root holds no record of it, only under current read
// authority. The append-only ledger can gain an attempt while a cold load is
// outside all gates, so it is reconciled under that authority before
// disclosure. At most one cold read and one retained observation occur; no
// lease is renewed.
func (on Slotted) Observe(ctx context.Context, query ObserveQuery) (*ObserveResult, error) {
	c := on.c
	request, operation := query.Request, query.OperationID
	if !c.ready() || ctx == nil || ctx.Err() != nil || !c.d.Valid(operation) || !c.d.Valid(request.WorkspaceID) || !state.RelativePath(request.RelativePath) {
		return nil, invalidRequest()
	}
	guard, err := on.observation(ctx)
	if err != nil {
		return nil, err
	}
	owner := state.Owner{OperationID: operation, OwnerID: c.d.OwnerID, ProfileID: c.d.ProfileID, ComputerID: c.d.ComputerID}
	identity := owner.Identity()
	// Even an in-memory refusal is observed only under current read authority.
	if err := guard.WithMutationObservation(ctx, identity, request.WorkspaceID, request.RelativePath, func() error { return nil }); err != nil {
		return nil, err
	}
	for observation := 0; observation < 2; observation++ {
		var original *Attempt
		var engine capability.MutationAttempt
		exists, repeat := false, false
		var refused error
		c.d.Ledger.With(func(held repo.LedgerHeld[*Attempt]) {
			original, exists = held.Attempt(operation)
			switch {
			case !exists:
			case held.Entry(operation).Rested && held.Failure(operation) != nil:
				// Refused before the engine: the journal has nothing of it.
				err = held.Failure(operation)
			case held.Entry(operation).Earlier:
				// The journal's record answers, as for a cold owner.
				repeat = true
			case original == nil || original.workspace != request.WorkspaceID || original.path != request.RelativePath:
				refused = bounded("COMPUTER_MUTATION_OPERATION_CONFLICT", "operation-store")
			case held.Entry(operation).Phase == ledger.Pending:
				refused = bounded("COMPUTER_MUTATION_IN_PROGRESS", "operation-store")
			default:
				engine, err = original.engine, held.Failure(operation)
			}
		})
		if refused != nil {
			return nil, refused
		}
		var observer capability.MutationObserver
		switch {
		case repeat:
			observer, err = c.d.Engine.Observer(owner, guard)
		case exists && engine == nil && err == nil:
			return nil, invalidRequest()
		case exists && engine == nil:
			return nil, err
		case exists:
			observer, err = engine.Observer(guard)
		default:
			observer, err = c.d.Engine.Observer(owner, guard)
		}
		if err != nil {
			return nil, err
		}
		out, err := observer.Observe(ctx, request.WorkspaceID, request.RelativePath)
		if err != nil {
			out, err = nil, &Boundary{Err: err}
		} else if out == nil {
			err = &Boundary{}
		}
		if !exists {
			appeared := false
			checkErr := guard.WithMutationObservation(ctx, identity, request.WorkspaceID, request.RelativePath, func() error {
				c.d.Ledger.With(func(held repo.LedgerHeld[*Attempt]) { _, appeared = held.Attempt(operation) })
				return nil
			})
			if checkErr != nil {
				return nil, checkErr
			}
			if appeared {
				continue // Inspect the original retained owner outside both gates.
			}
		} else if original != nil && settled(out, err) {
			c.d.Ledger.With(func(held repo.LedgerHeld[*Attempt]) {
				if current, _ := held.Attempt(operation); current == original {
					held.Settle(operation, true)
				}
			})
		}
		if err != nil {
			return nil, err
		}
		return &ObserveResult{Response: out}, nil
	}
	return nil, outcomeUnknown()
}

// ConnectorObservation names the target of one connector mutation.
type ConnectorObservation struct{ WorkspaceID, RelativePath string }

// observation admits one read lease for this slot.
func (on Slotted) observation(ctx context.Context) (capability.CurrentMutationObservation, error) {
	c := on.c
	if c == nil || on.slot == nil || !on.slot.Routed() {
		return nil, c.unavailable()
	}
	lease, err := on.slot.Admit(ctx, authority.Read)
	if err != nil {
		return nil, err
	}
	return &observation{profile: c.d.ProfileID, owner: c.d.OwnerID,
		computer: c.d.ComputerID, lease: lease, clock: c.d.Clock, valid: c.d.Valid}, nil
}

// observation is one ordinary READ lease protecting a retained receipt
// lookup. It is unrelated to the original write lease and cannot dispatch
// another mutation. The trusted root selects the live connector and stable
// profile before any request lookup.
type observation struct {
	profile, owner, computer string
	lease                    capability.Execution
	clock                    port.Clock
	valid                    func(string) bool
}

func (c *Service) unavailable() error {
	if c == nil || c.d.Unavailable == nil {
		return authority.Fail("COMPUTER_AUTHORITY_STORE_UNAVAILABLE", "authority-store")
	}
	return c.d.Unavailable()
}

// WithMutationObservation runs inspect once under the lease's current READ
// authority for path in workspace.
func (s *observation) WithMutationObservation(ctx context.Context, identity state.Identity, workspace, path string, inspect func() error) error {
	if s == nil || s.lease == nil || s.clock == nil || s.valid == nil || ctx == nil || ctx.Err() != nil || inspect == nil ||
		!state.ValidIdentity(identity) || identity.Scope != state.ScopeConnector || identity.OwnerID != s.owner ||
		identity.ProfileID != s.profile || identity.ComputerID != s.computer || !s.valid(workspace) || !state.RelativePath(path) {
		return authority.Fail("COMPUTER_INVALID_REQUEST", "contract")
	}
	b := s.lease.Binding()
	if b.OwnerID != s.owner {
		return authority.Fail("AUTHORITY_OWNER_MISMATCH", "task-grant")
	}
	calls := 0
	var inspected error
	err := s.lease.WithSnapshot(ctx, b.ParticipantID, func(snapshot port.AccessSnapshot) error {
		calls++
		reject := func(err error) error { inspected = err; return err }
		if calls != 1 {
			return reject(authority.Fail("COMPUTER_AUTHORITY_STORE_UNAVAILABLE", "authority-store"))
		}
		now := s.clock.Now()
		if ctx.Err() != nil || !now.Before(s.lease.Deadline()) {
			return reject(authority.Fail("AUTHORITY_EXPIRED", "task-grant"))
		}
		p, a := snapshot.Participant, snapshot.Approval
		if p == nil || a == nil || p.ParticipantID != b.ParticipantID || p.Grant.ComputerID != s.computer || a.ComputerID != s.computer {
			return reject(authority.Fail("AUTHORITY_COMPUTER_MISMATCH", "computer-policy"))
		}
		scope, ok := authority.FindScope(p.Grant, workspace)
		if !ok || !authority.CanonicalPath(scope.Root) {
			return reject(authority.Fail("AUTHORITY_PATH_DENIED", "task-grant"))
		}
		action := authority.Action{Identity: b.Identity, Operation: authority.Operation{Kind: authority.Read,
			WorkspaceID: workspace, Path: strings.TrimSuffix(scope.Root, "/") + "/" + path}}
		if err := authority.AuthorizeComputer(p.Clone(), a.Clone(), action, now); err != nil {
			return reject(err)
		}
		return reject(inspect())
	})
	if err != nil {
		return err
	}
	if calls != 1 {
		return authority.Fail("COMPUTER_AUTHORITY_STORE_UNAVAILABLE", "authority-store")
	}
	if ctx.Err() != nil {
		return authority.Fail("AUTHORITY_EXPIRED", "task-grant")
	}
	return inspected
}
