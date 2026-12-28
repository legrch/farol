package session

import (
	"context"
	"errors"
	"time"

	"github.com/legrch/farol/apps/engine/modules/computer/app/port"
	"github.com/legrch/farol/apps/engine/modules/computer/app/ports/repo"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/connector"
)

// CloseCommand closes the current slot. The caller has already validated the
// request's wire shape. Binding must equal the current slot's binding.
// OriginalStopParent names an original C7 Stop parent, or is empty. Ordinary
// is a Close without a reason, the only kind that may retain its participant;
// OwnerStop is a Close for an owner stop. OwnerID, ComputerID and Ledger are
// recorded in the closed origin.
//
// Acknowledge builds the Close reply at the edge from the recovery
// disposition and returns the digest of its exact wire bytes. It runs inside
// this admitted Close, so the closed slot is never observable without it.
type CloseCommand struct {
	OperationID        string
	Binding            connector.Binding
	OriginalStopParent string
	Ordinary           bool
	OwnerStop          bool
	// ClientGone: nothing reads the endpoint's files again.
	ClientGone  bool
	OwnerID     string
	ComputerID  string
	Ledger      repo.ConnectorLedger
	Acknowledge func(recovery string) (digest string, err error)
}

// shaped reports a command within the limits of the values it names. No parent
// is an ordinary command.
func (c CloseCommand) shaped() bool {
	return c.Binding.Valid() && (c.OriginalStopParent == "" || connector.ValidID(c.OriginalStopParent))
}

// CloseResult is the recovery disposition the acknowledgement carries.
type CloseResult struct {
	Recovery string
}

// Close closes the current slot of exactly the given binding. An original
// Stop Close is admitted only for the connector its parent recorded; an
// ordinary Close unless an original Stop reads as pending. The operation ID is
// claimed before any close IO; a failed close keeps the slot and its memoized
// error, and every later Close returns that error without new IO.
func (s *Service[A]) Close(ctx context.Context, cmd CloseCommand) (*CloseResult, error) {
	if err := s.enter(ctx); err != nil {
		return nil, err
	}
	defer s.admission.Leave()
	if ctx.Err() != nil || cmd.Acknowledge == nil || s.current == nil || s.current.opened.Endpoint.Binding != cmd.Binding {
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
		Ledger: cmd.Ledger, Attachment: slot.attachment, sequence: s.closedSequence}
	// The original endpoint close and journal withdrawal already acknowledged.
	// Presentation refusal can hide stopped health, never erase that Close.
	if cmd.OwnerStop && slot.owner != nil && slot.owner.ConfirmOwnerStop(ctx) == nil {
		s.closed.OwnerStopped = true
		s.closed.Retired = true
	}
	disposition := s.recoveryDisposition(ctx, s.closed.Recovery(), false)
	digest, err := cmd.Acknowledge(disposition)
	if err != nil {
		return nil, s.unavailable()
	}
	s.closedParentID, s.closedOperationID, s.closedDigest = parent, cmd.OperationID, digest
	return &CloseResult{Recovery: disposition}, nil
}

// revocationBound is the time a Settle gives the journal to read, revoke and
// read back: the wait for the endpoint may have used up its caller's bound.
const revocationBound = 3 * time.Second

// SettleCommand asks to let go of a slot whose Open or Close ended unknown.
type SettleCommand struct {
	// ClientGone: nothing reads the endpoint's files again.
	ClientGone bool
}

// SettleResult is empty: an error is the only other answer.
type SettleResult struct{}

// Settle is the way out of such a slot, for the owner's Stop alone. A slot
// whose Close was never asked is closed. After a Close which did not come to its
// end nothing of its endpoint is asked twice: the handlers and the renewal are
// only awaited, and a slot where either still lives is kept. Once both are done,
// a participant the journal still reads is revoked: a Close that ran out of time
// never wrote that, and the read proves it. The slot is let go where the journal
// reads back no live participant of it: its guard is closed, so nothing is
// admitted under it again. Anything else keeps the slot and answers why.
func (s *Service[A]) Settle(ctx context.Context, cmd SettleCommand) (*SettleResult, error) {
	if err := s.enter(ctx); err != nil {
		return nil, err
	}
	defer s.admission.Leave()
	if ctx.Err() != nil || s.restriction == nil {
		return nil, s.unavailable()
	}
	if restricted, err := s.restriction.StopRestricted(ctx); err != nil || restricted {
		return nil, s.unavailable()
	}
	slot := s.current
	if slot == nil {
		return &SettleResult{}, nil
	}
	if slot.closing || s.closeSlot(ctx, "", false) != nil {
		if err := s.abandon(ctx, slot); err != nil {
			return nil, errors.Join(slot.closeErr, err, s.unavailable())
		}
	}
	slot.retire(cmd.ClientGone)
	return &SettleResult{}, nil
}

// abandon lets go of a slot whose Close did not come to its end, as Settle says.
func (s *Service[A]) abandon(ctx context.Context, slot *Slot[A]) error {
	if err := slot.quiet(ctx); err != nil {
		return err
	}
	own, done := s.ofItsOwn(ctx, revocationBound)
	defer done()
	live, err := s.participates(own, slot.participantID)
	if err != nil {
		return err
	}
	var revoked error
	if live {
		// The read back alone says how it went.
		revoked = s.root.WithdrawConnector(own, slot.participantID)
		live, err = s.participates(own, slot.participantID)
	}
	if err != nil || live {
		return errors.Join(revoked, err, s.unavailable())
	}
	s.current = nil
	return nil
}

// ofItsOwn is a context which the caller's end does not end, for the time given.
func (s *Service[A]) ofItsOwn(ctx context.Context, limit time.Duration) (context.Context, func()) {
	own, cancel := context.WithCancel(context.WithoutCancel(ctx))
	expired, stop := s.timers.Timer(limit)
	go func() {
		select {
		case <-expired:
			cancel()
		case <-own.Done():
		}
	}()
	return own, func() {
		stop()
		cancel()
	}
}

// participates reads whether the journal holds a live participant of that ID.
func (s *Service[A]) participates(ctx context.Context, id string) (live bool, err error) {
	err = s.journal.WithSnapshot(ctx, id, func(v port.AccessSnapshot) error {
		live = v.Participant != nil
		return nil
	})
	return live, err
}

// quiet reports that no handler of the slot's endpoint and no renewal of it
// lives. It asks neither of them anything twice: a repeated Close of a transport
// only awaits the one close, and the renewal was told to end by closeSlot. The
// endpoint of a failed start has no listener: it has no handler to await, and
// its Close can only fail.
func (s *Slot[A]) quiet(ctx context.Context) error {
	if s.transport != nil && s.transport.Endpoint() != (connector.Endpoint{}) {
		if err := s.transport.Close(ctx); err != nil {
			return err
		}
	}
	if s.renewalDone == nil {
		return nil
	}
	select {
	case <-s.renewalDone:
		return nil
	default:
	}
	select {
	case <-s.renewalDone:
		return nil
	case <-ctx.Done():
		return ctx.Err()
	}
}

// retire removes the files of a slot's closed endpoint where nothing reads them
// again.
func (s *Slot[A]) retire(clientGone bool) {
	if clientGone && s.transport != nil {
		s.transport.Retire()
	}
}

// closeSlot retires the current slot. Negative authority precedes all
// shutdown IO; the renewal is cancelled and joined before the endpoint closes.
// retain releases a clean slot's participant for the next Open of the same
// connector generation instead of revoking it; see Participant.
func (s *Service[A]) closeSlot(ctx context.Context, originalStopParent string, retain bool) error {
	slot := s.current
	if slot == nil {
		return nil
	}
	if slot.closing {
		return slot.closeErr
	}
	slot.closing = true
	slot.guard.Close() // Negative authority precedes all shutdown IO.
	s.root.DetachRenewal(slot.attachment)
	var failures []error
	if slot.renewalCancel != nil {
		slot.renewalCancel()
		select {
		case <-slot.renewalDone:
		case <-ctx.Done():
			failures = append(failures, ctx.Err())
		}
	}
	if slot.startupUncertain {
		failures = append(failures, s.unavailable())
	}
	if slot.transport != nil {
		failures = append(failures, slot.transport.Close(ctx))
	}
	released := false
	if !s.root.Resumable() {
		retain = false
	}
	if slot.owner != nil {
		switch {
		case originalStopParent != "":
			failures = append(failures, slot.owner.WithdrawOriginalStop(ctx, originalStopParent))
		// Release only when every earlier close step acknowledged; otherwise
		// the one durable revocation attempt below is kept, as before.
		case retain && slot.participant != nil && errors.Join(failures...) == nil && slot.owner.Release(ctx) == nil:
			released = true
		default:
			failures = append(failures, slot.owner.Withdraw(ctx))
		}
	}
	slot.closeErr = errors.Join(failures...)
	if slot.closeErr == nil {
		s.current = nil
		if released {
			s.retained = slot.participant
		}
	}
	return slot.closeErr
}
