package session

import (
	"context"

	"github.com/legrch/farol/apps/engine/modules/computer/domain/connector/wire"
)

// CloseCommand closes the current slot. The caller has already validated the
// request's wire shape. Binding must equal the current slot's binding.
// OriginalStopParent names an original C7 Stop parent, or is empty. Ordinary
// is a Close without a reason, the only kind that may retain its participant;
// OwnerStop is a Close for an owner stop. OwnerID and ComputerID are recorded
// in the closed origin.
type CloseCommand struct {
	OperationID        string
	Binding            wire.Binding
	OriginalStopParent string
	Ordinary           bool
	OwnerStop          bool
	// ClientGone: nothing reads the endpoint's files again.
	ClientGone bool
	OwnerID    string
	ComputerID string
}

// CloseResult is the recovery disposition the acknowledgement carries.
type CloseResult struct {
	Recovery string
}

// boundClose holds the receipt writer for this close alone.
type boundClose struct {
	sessions    StartSessions
	acknowledge func(string) (string, error)
}

// For binds the receipt writer before admission. It records the recovery
// disposition and returns the digest while the closed slot is still guarded.
func For(s StartSessions, acknowledge func(string) (string, error)) boundClose {
	return boundClose{s, acknowledge}
}

// Close applies the command with this call's receipt writer.
func (c boundClose) Close(ctx context.Context, cmd CloseCommand) (*CloseResult, error) {
	return c.sessions.close(ctx, cmd, c.acknowledge)
}

// close closes the current slot of exactly the given binding. An original
// Stop Close is admitted only for the connector its parent recorded; an
// ordinary Close unless an original Stop reads as pending. The operation ID is
// claimed before any close IO; a failed close keeps the slot and its memoized
// error, and every later Close returns that error without new IO.
func (s *Service[A]) close(ctx context.Context, cmd CloseCommand, acknowledge func(string) (string, error)) (*CloseResult, error) {
	// Read before the wait: a ledger composed meanwhile is not the origin's.
	ledger := s.home.Ledger()
	if err := s.enter(ctx); err != nil {
		return nil, err
	}
	defer s.admission.Leave()
	if ctx.Err() != nil || acknowledge == nil || s.current == nil || s.current.opened.Endpoint.Binding != cmd.Binding {
		return nil, s.unavailable()
	}
	parent := cmd.OriginalStopParent
	if parent != "" {
		b := cmd.Binding
		if s.originalStop == nil || s.originalStop.ValidateOriginalStopConnector(ctx, parent, b.BuildID,
			b.BackendGeneration, b.RuntimeID, b.ConnectorGeneration) != nil {
			return nil, s.unavailable()
		}
	} else {
		if s.restriction == nil {
			return nil, s.unavailable()
		}
		// A journal that cannot be read holds no Close: it only takes away, and
		// what the dead store then does not record is the Close's own failure.
		if restricted, err := s.restriction.StopRestricted(ctx); err == nil && restricted {
			return nil, s.unavailable()
		}
	}
	if err := s.root.Claim(cmd.OperationID); err != nil {
		return nil, err
	}
	slot := s.current
	if err := s.closeSlot(ctx, parent, parent == "" && cmd.Ordinary); err != nil {
		return nil, err
	}
	slot.retire(cmd.ClientGone)
	s.closedSequence++
	s.closed = &Closed[A]{Binding: cmd.Binding, Publication: slot.publication, OwnerID: cmd.OwnerID, ComputerID: cmd.ComputerID,
		Ledger: ledger, Attachment: slot.attachment, sequence: s.closedSequence}
	// The receipt of an earlier close never answers for this one.
	s.closedParentID, s.closedOperationID, s.closedDigest = "", "", ""
	// The original endpoint close and journal withdrawal already acknowledged.
	// Presentation refusal can hide stopped health, never erase that Close.
	if cmd.OwnerStop && slot.owner != nil && slot.owner.ConfirmOwnerStop(ctx) == nil {
		s.closed.OwnerStopped = true
		s.closed.Retired = true
	}
	disposition := s.recoveryDisposition(ctx, s.closed.Recovery(), false)
	digest, err := acknowledge(disposition)
	if err != nil {
		if s.retained != nil {
			s.retained.background.close()
		}
		return nil, s.unavailable()
	}
	s.closedParentID, s.closedOperationID, s.closedDigest = parent, cmd.OperationID, digest
	return &CloseResult{Recovery: disposition}, nil
}

// shaped reports a command within the limits of the values it names. No parent
// is an ordinary command.
func (c CloseCommand) shaped() bool {
	return c.Binding.Valid() && (c.OriginalStopParent == "" || wire.ValidID(c.OriginalStopParent))
}
