package bridge

import (
	"context"

	capabilityport "github.com/legrch/farol/apps/engine/modules/computer/app/ports/capability"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/connector"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/identity"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/workspace"
)

// Close closes the session within its own bound, so that a second close does not
// wait for this one without a limit. Under an original stop nothing is asked
// unless a session is open. The owner's Stop over an open or a close that ended
// unknown settles the session instead.
func (s *Capability) Close(ctx context.Context, order capabilityport.CloseOrder) (connector.Closure, error) {
	s.Closes.Lock()
	defer s.Closes.Unlock()
	if order.OriginalStopParent != "" {
		s.State.Lock()
		unknown, open := s.pending || s.blocked, s.current != nil
		s.State.Unlock()
		switch {
		case unknown:
			return connector.Closure{}, errCloseUnconfirmed
		case !open:
			return connector.Closure{}, errStopAbsent
		}
	} else if order.Ended == connector.EndedByOwner {
		s.State.Lock()
		unknown := s.blocked && !s.pending
		s.State.Unlock()
		if unknown {
			return connector.Closure{}, s.settle(ctx, order.ClientGone)
		}
	}
	return s.close(ctx, order)
}

// settle lets go of what an open or a close left unknown, where the session can
// prove that nothing of it is live. No session is named afterwards, and no
// recovery starts from it.
func (s *Capability) settle(ctx context.Context, clientGone bool) error {
	bounded, cancel := s.Deadlines.WithTimeout(ctx, closeBound)
	defer cancel()
	if err := s.Sessions.Settle(bounded, clientGone); err != nil {
		return errCloseUnconfirmed
	}
	s.State.Lock()
	defer s.State.Unlock()
	s.blocked, s.current, s.closure, s.consumed, s.ended = false, nil, nil, false, ""
	return nil
}

// close asks the session for one close of what was opened here.
func (s *Capability) close(ctx context.Context, order capabilityport.CloseOrder) (connector.Closure, error) {
	none := connector.Closure{}
	// A close under way needs no mark of its own: closes admits one at a time,
	// and the session stays current, which refuses an open, until it ends.
	s.State.Lock()
	current, unknown := s.current, s.pending || s.blocked
	s.State.Unlock()
	switch {
	case unknown:
		return none, errCloseUnconfirmed
	case current == nil:
		return none, nil
	}
	operation := s.IDs.NewID()
	closed, digest, err := s.acknowledged(ctx, operation, *current, order)

	s.State.Lock()
	defer s.State.Unlock()
	if err != nil {
		s.blocked = true
		return none, err
	}
	s.current, s.closure, s.consumed, s.ended = nil, &closed, false, order.Ended
	return connector.Closure{
		Closed:      true,
		Binding:     closed.Binding,
		Recovery:    closed.Recovery,
		OperationID: operation,
		Digest:      digest,
	}, nil
}

// acknowledged asks one close within its bound and answers its receipt. The
// session retains the receipt's digest as part of the close itself, so it is
// taken before the session answers.
func (s *Capability) acknowledged(ctx context.Context, operation string, current identity.Binding, order capabilityport.CloseOrder) (connector.CloseReceipt, string, error) {
	id := s.Home.Identity()
	receipt, digest := connector.CloseReceipt{Binding: current}, ""
	byOwner := order.Ended == connector.EndedByOwner
	command := connector.CloseCommand{
		OperationID:        operation,
		Binding:            current,
		OriginalStopParent: order.OriginalStopParent,
		Ordinary:           !byOwner,
		OwnerStop:          byOwner,
		ClientGone:         order.ClientGone,
		OwnerID:            id.OwnerID,
		ComputerID:         id.ComputerID,
	}
	acknowledge := func(recovery string) (_ string, err error) {
		receipt.Recovery = recovery
		digest, err = s.Digests.CloseDigest(receipt)
		return digest, err
	}
	if !command.Shaped() {
		return connector.CloseReceipt{}, "", workspace.Unavailable()
	}
	bounded, cancel := s.Deadlines.WithTimeout(ctx, closeBound)
	defer cancel()
	if _, err := s.Sessions.Close(bounded, capabilityport.StartSessionsCloseParams{
		Command:     command,
		Acknowledge: acknowledge,
	}); err != nil {
		return connector.CloseReceipt{}, "", err
	}
	return receipt, digest, nil
}
