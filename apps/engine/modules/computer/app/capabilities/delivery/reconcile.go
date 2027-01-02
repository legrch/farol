package delivery

import (
	"context"

	capabilityport "github.com/legrch/farol/apps/engine/modules/computer/app/ports/capability"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/delivery"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/mutation"
)

// observe never mints a permit or dispatches. Original generation is retained
// across restart/current generation changes. A retained result is immutable.
// Known durable ACK replays from memory without loading or saving again.
func (s *owner) observe(ctx context.Context, pending delivery.Pending) (*mutation.Outcome, error) {
	a, err := s.reconcile(ctx, pending)
	if err != nil {
		return nil, err
	}
	return a.result.Clone(), nil
}

// offer exposes a delivery receipt, not an ACK or execution permission.
// Prepared is observable but cannot be offered for terminal UI delivery.
func (s *owner) offer(ctx context.Context, pending delivery.Pending) (*receipt, error) {
	a, err := s.reconcile(ctx, pending)
	if err != nil {
		return nil, err
	}
	if a.result.Phase == "prepared" {
		return nil, errNotReady
	}
	if a.uncertain && (a.receipt == nil || !a.receipt.acknowledged) {
		if err := s.invalidate(ctx, a.binding); err != nil {
			return nil, err
		}
	}
	if a.receipt == nil {
		retention := memoryOnly
		if a.result.Publication == "durable" {
			retention = durable
		}
		a.receipt = &receipt{
			pending:   a.binding,
			result:    *a.result.Clone(),
			retention: retention,
		}
	}
	return a.receipt, nil
}

func (s *owner) reconcile(ctx context.Context, pending delivery.Pending) (*attempt, error) {
	if err := live(ctx); err != nil {
		return nil, err
	}
	if !pending.Valid() || !s.owns(pending) {
		return nil, errInvalid
	}
	a := s.attempts[pending.OperationID]
	if a != nil && a.binding != pending {
		return nil, errConflict
	}
	if a != nil && a.receipt != nil && a.receipt.acknowledged {
		return a, nil
	}
	snapshot, err := s.load(ctx)
	if err != nil {
		return nil, err
	}
	if !snapshot.Pending.Same(&pending) {
		return nil, errConflict
	}
	if a == nil {
		if len(s.attempts) >= maxAttempts {
			return nil, errCapacity
		}
		a = &attempt{binding: pending}
		s.attempts[pending.OperationID] = a
	}
	if a.result == nil || a.result.Phase == "prepared" {
		out, callErr := s.outcomes.Observe(ctx, capabilityport.SettingsEditsObserveParams{
			Selected: s.selection(pending),
			Observation: capabilityport.EditObservation{
				WorkspaceID:  pending.WorkspaceID,
				RelativePath: pending.RelativePath,
			},
		})
		if callErr != nil || out == nil {
			out = pending.Unknown()
		}
		if !pending.Answered(s.identity.OwnerID, s.identity.ComputerID, out) {
			s.retain(a, pending.Unknown())
			return nil, errInvalid
		}
		s.retain(a, out)
	}
	if ctx.Err() != nil {
		return nil, ctx.Err()
	}
	return a, nil
}
