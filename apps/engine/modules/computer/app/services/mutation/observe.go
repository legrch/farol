package mutation

import (
	"context"
	"strings"

	"github.com/legrch/farol/apps/engine/kernel/app/pkg/clock"
	capabilityport "github.com/legrch/farol/apps/engine/modules/computer/app/ports/capability"
	clientport "github.com/legrch/farol/apps/engine/modules/computer/app/ports/client"
	repoport "github.com/legrch/farol/apps/engine/modules/computer/app/ports/repo"
	"github.com/legrch/farol/apps/engine/modules/computer/domain"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/authority"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/identity"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/mutation"
)

// ObserveQuery reads one connector mutation's result.
type ObserveQuery struct {
	OperationID string
	Request     ConnectorObservation
}

// ObserveResult is the attempt's retained or stored result.
type ObserveResult struct {
	Response *mutation.ConnectorOutcome
}

// Observe discloses the original attempt's retained result, or the stored
// result when this root holds no record of it, only under current read
// authority. The append-only ledger can gain an attempt while a cold load is
// outside all gates, so it is reconciled under that authority before
// disclosure. At most one cold read and one retained observation occur; no
// lease is renewed.
func (on Slotted) Observe(ctx context.Context, q ObserveQuery) (*ObserveResult, error) {
	c := on.c
	request, operation := q.Request, q.OperationID
	engines, ready := c.ready()
	if !ready || ctx == nil || ctx.Err() != nil || !c.d.Valid(operation) || !c.d.Valid(request.WorkspaceID) || !mutation.RelativePath(request.RelativePath) {
		return nil, mutation.InvalidRequest()
	}
	id := c.d.Identity()
	guard, err := on.observation(ctx, id)
	if err != nil {
		return nil, err
	}
	owner := mutation.Owner{
		OperationID: operation,
		OwnerID:     id.OwnerID,
		ProfileID:   id.ProfileID,
		ComputerID:  id.ComputerID,
	}
	bindingID := owner.Identity()
	// Even an in-memory refusal is observed only under current read authority.
	if err := guard.WithMutationObservation(ctx, capabilityport.WithMutationObservationParams{
		Identity:     bindingID,
		WorkspaceID:  request.WorkspaceID,
		RelativePath: request.RelativePath,
		Inspect:      func() error { return nil },
	}); err != nil {
		return nil, err
	}
	for observation := 0; observation < 2; observation++ {
		found, err := c.d.Writes.Find(capabilityport.WriteFindParams{
			Operation: operation,
			Workspace: request.WorkspaceID,
			Path:      request.RelativePath,
			Caller:    guard.Client(),
		})
		if err != nil {
			return nil, err
		}
		exists, repeat, engine := !found.Missing(), found.Earlier(), found.Engine()
		err = found.Failure()
		var observer capabilityport.MutationObserver
		switch {
		case repeat:
			observer, err = engines.Observer(capabilityport.MutationEngineObserverParams{
				Owner:   owner,
				Current: guard,
			})
		case exists && engine == nil && err == nil:
			return nil, mutation.InvalidRequest()
		case exists && engine == nil:
			return nil, err
		case exists:
			observer, err = engine.Observer(guard)
		default:
			observer, err = engines.Observer(capabilityport.MutationEngineObserverParams{
				Owner:   owner,
				Current: guard,
			})
		}
		if err != nil {
			return nil, err
		}
		out, err := observer.Observe(ctx, capabilityport.MutationObserveParams{
			WorkspaceID:  request.WorkspaceID,
			RelativePath: request.RelativePath,
		})
		if err != nil {
			out, err = nil, &domain.MutationBoundary{Err: err}
		} else if out == nil {
			err = &domain.MutationBoundary{}
		}
		if !exists {
			appeared := false
			checkErr := guard.WithMutationObservation(ctx, capabilityport.WithMutationObservationParams{
				Identity:     bindingID,
				WorkspaceID:  request.WorkspaceID,
				RelativePath: request.RelativePath,
				Inspect: func() error {
					appeared = found.Appeared()
					return nil
				},
			})
			if checkErr != nil {
				return nil, checkErr
			}
			if appeared {
				continue // Inspect the original retained owner outside both gates.
			}
		} else if settled(out, err) {
			found.Settle()
		}
		if err != nil {
			return nil, err
		}
		return &ObserveResult{Response: out}, nil
	}
	return nil, mutation.UnknownOutcome()
}

// ConnectorObservation names the target of one connector mutation.
type ConnectorObservation struct {
	WorkspaceID  string
	RelativePath string
}

// observation admits one read lease for this slot.
func (on Slotted) observation(ctx context.Context, id clientport.ConnectorIdentity) (capabilityport.CurrentMutationObservation, error) {
	c := on.c
	if c == nil || on.slot == nil || !on.slot.Routed() || !on.slot.Host().Client.Valid() {
		return nil, c.unavailable()
	}
	lease, err := on.slot.Admit(ctx, authority.Read)
	if err != nil {
		return nil, err
	}
	return &observation{
		client:   on.slot.Host().Client,
		profile:  id.ProfileID,
		owner:    id.OwnerID,
		computer: id.ComputerID,
		lease:    lease,
		clock:    c.d.Clock(),
		valid:    c.d.Valid,
	}, nil
}

// observation is one ordinary READ lease protecting a retained receipt
// lookup. It is unrelated to the original write lease and cannot dispatch
// another mutation. The trusted root selects the live connector and stable
// profile before any request lookup.
type observation struct {
	client   identity.Client
	profile  string
	owner    string
	computer string
	lease    capabilityport.Execution
	clock    clock.Clock
	valid    func(string) bool
}

func (c *Service) unavailable() error {
	if c == nil || c.d.Unavailable == nil {
		return authority.Fail("COMPUTER_AUTHORITY_STORE_UNAVAILABLE", "authority-store")
	}
	return c.d.Unavailable()
}

func (s *observation) Client() identity.Client { return s.client }

// WithMutationObservation runs inspect once under the lease's current READ
// authority for path in workspace.
func (s *observation) WithMutationObservation(ctx context.Context, params capabilityport.WithMutationObservationParams) error {
	bindingID := params.Identity
	workspace := params.WorkspaceID
	path := params.RelativePath
	inspect := params.Inspect

	if s == nil || s.lease == nil || s.clock == nil || s.valid == nil || ctx == nil || ctx.Err() != nil || inspect == nil ||
		!mutation.ValidIdentity(bindingID) || bindingID.Scope != mutation.ScopeConnector || bindingID.OwnerID != s.owner ||
		bindingID.ProfileID != s.profile || bindingID.ComputerID != s.computer || !s.valid(workspace) || !mutation.RelativePath(path) {
		return authority.Fail("COMPUTER_INVALID_REQUEST", "contract")
	}
	b := s.lease.Binding()
	if b.OwnerID != s.owner {
		return authority.Fail("AUTHORITY_OWNER_MISMATCH", "task-grant")
	}
	calls := 0
	var inspected error
	err := s.lease.WithSnapshot(ctx, repoport.WithSnapshotParams{
		ParticipantID: b.ParticipantID,
		Inspect: func(snapshot authority.Snapshot) error {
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
			action := authority.Action{
				Identity: b.Identity,
				Operation: authority.Operation{
					Kind:        authority.Read,
					WorkspaceID: workspace,
					Path:        strings.TrimSuffix(scope.Root, "/") + "/" + path,
				},
			}
			if err := authority.AuthorizeComputer(p.Clone(), a.Clone(), action, now); err != nil {
				return reject(err)
			}
			return reject(inspect())
		},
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
