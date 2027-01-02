package session

import (
	"context"
	"errors"
	"time"

	"github.com/legrch/farol/apps/engine/modules/computer/domain/authority"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/connector"
)

// Settle is the way out of such a slot, for the owner's Stop alone. A slot
// whose Close was never asked is closed. After a Close which did not come to its
// end nothing of its endpoint is asked twice: the handlers and the renewal are
// only awaited, and a slot where either still lives is kept. Once both are done,
// a participant the journal still reads is revoked: a Close that ran out of time
// never wrote that, and the read proves it. The slot is let go where the journal
// reads back no live participant of it: its guard is closed, so nothing is
// admitted under it again. Anything else keeps the slot and answers why.
// clientGone: nothing reads the endpoint's files again.
func (s *Capability[A]) Settle(ctx context.Context, clientGone bool) error {
	if err := s.enter(ctx); err != nil {
		return err
	}
	defer s.admission.Leave()
	if ctx.Err() != nil || s.restriction == nil {
		return s.unavailable()
	}
	if restricted, err := s.restriction.StopRestricted(ctx); err != nil || restricted {
		return s.unavailable()
	}
	slot := s.current
	if slot == nil {
		return nil
	}
	if slot.closing || s.closeSlot(ctx, "", false) != nil {
		if err := s.abandon(ctx, slot); err != nil {
			return errors.Join(slot.closeErr, err, s.unavailable())
		}
	}
	slot.retire(clientGone)
	return nil
}

// revocationBound is the time a Settle gives the journal to read, revoke and
// read back: the wait for the endpoint may have used up its caller's bound.
const revocationBound = 3 * time.Second

// abandon lets go of a slot whose Close did not come to its end, as Settle says.
func (s *Capability[A]) abandon(ctx context.Context, slot *Slot[A]) error {
	if err := slot.quiet(ctx); err != nil {
		return err
	}
	return s.gate.HoldWithdrawal(ctx, func() error {
		return s.reconcile(ctx, slot.participantID)
	})
}

// Keep publication out until the journal confirms the withdrawal.
func (s *Capability[A]) reconcile(ctx context.Context, id string) error {
	own, done := s.ofItsOwn(ctx, revocationBound)
	defer done()
	live, err := s.participates(own, id)
	if err != nil {
		return err
	}
	var revoked error
	if live {
		// The read back alone says how it went.
		revoked = s.root.WithdrawConnector(own, id)
		live, err = s.participates(own, id)
	}
	if err != nil || live {
		return errors.Join(revoked, err, s.unavailable())
	}
	s.current = nil
	return nil
}

// ofItsOwn is a context which the caller's end does not end, for the time given.
func (s *Capability[A]) ofItsOwn(ctx context.Context, limit time.Duration) (context.Context, func()) {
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
func (s *Capability[A]) participates(ctx context.Context, id string) (live bool, err error) {
	err = s.journal.WithSnapshot(ctx, id, func(v authority.Snapshot) error {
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
