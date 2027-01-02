package session

import (
	"context"

	capabilityport "github.com/legrch/farol/apps/engine/modules/computer/app/ports/capability"
	repoport "github.com/legrch/farol/apps/engine/modules/computer/app/ports/repo"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/workspace"
)

// Close closes the current slot of exactly the given binding. An original
// Stop Close is admitted only for the connector its parent recorded; an
// ordinary Close unless an original Stop reads as pending. The operation ID is
// claimed before any close IO; a failed close keeps the slot and its memoized
// error, and every later Close returns that error without new IO. acknowledge
// records the recovery disposition and returns the digest while the closed slot
// is still guarded; the answer is that disposition.
func (s *Capability[A]) Close(ctx context.Context, params capabilityport.StartSessionsCloseParams) (string, error) {
	cmd := params.Command
	acknowledge := params.Acknowledge

	// Read before the wait: a ledger composed meanwhile is not the origin's.
	ledger := s.home.Ledger()
	if err := s.enter(ctx); err != nil {
		return "", err
	}
	defer s.admission.Leave()
	if ctx.Err() != nil || acknowledge == nil || s.current == nil || s.current.opened.Endpoint.Binding != cmd.Binding {
		return "", workspace.Unavailable()
	}
	parent := cmd.OriginalStopParent
	if parent != "" {
		b := cmd.Binding
		if s.originalStop == nil || s.originalStop.ValidateOriginalStopConnector(ctx, repoport.ValidateOriginalStopConnectorParams{
			ParentID:            parent,
			BuildID:             b.BuildID,
			BackendGeneration:   b.BackendGeneration,
			RuntimeID:           b.RuntimeID,
			ConnectorGeneration: b.ConnectorGeneration,
		}) != nil {
			return "", workspace.Unavailable()
		}
	} else {
		if s.restriction == nil {
			return "", workspace.Unavailable()
		}
		// A journal that cannot be read holds no Close: it only takes away, and
		// what the dead store then does not record is the Close's own failure.
		if restricted, err := s.restriction.StopRestricted(ctx); err == nil && restricted {
			return "", workspace.Unavailable()
		}
	}
	if err := s.root.Claim(cmd.OperationID); err != nil {
		return "", err
	}
	slot := s.current
	if err := s.closeSlot(ctx, parent, parent == "" && cmd.Ordinary); err != nil {
		return "", err
	}
	slot.retire(cmd.ClientGone)
	s.closedSequence++
	s.closed = &closedSlot[A]{
		binding:     cmd.Binding,
		publication: slot.publication,
		ownerID:     cmd.OwnerID,
		computerID:  cmd.ComputerID,
		ledger:      ledger,
		attachment:  slot.attachment,
		sequence:    s.closedSequence,
	}
	if slot.participant != nil {
		s.closed.approval = slot.participant.Approval
	}
	// The receipt of an earlier close never answers for this one.
	s.closedParentID, s.closedOperationID, s.closedDigest = "", "", ""
	// The original endpoint close and journal withdrawal already acknowledged.
	// Presentation refusal can hide stopped health, never erase that Close.
	if cmd.OwnerStop && slot.owner != nil && slot.owner.ConfirmOwnerStop(ctx) == nil {
		s.closed.ownerStopped = true
		s.closed.retired = true
	}
	disposition := s.recoveryDisposition(ctx, s.closed.recovery(), false)
	digest, err := acknowledge(disposition)
	if err != nil {
		if s.retained != nil {
			s.retained.background.close()
		}
		return "", workspace.Unavailable()
	}
	s.closedParentID, s.closedOperationID, s.closedDigest = parent, cmd.OperationID, digest
	return disposition, nil
}
