package session

import (
	"context"
	"time"
)

// RenewalPeriod paces the proactive approval renewal of a started slot.
// Wall-clock expiry is rechecked on every new request after wake; the poll is
// only proactive coverage.
const RenewalPeriod = time.Minute

// startRenewal runs the slot's proactive renewal: one bounded attempt per
// RenewalPeriod tick until the slot's Close or the backend lifetime ends it.
// A failed attempt ends the renewal; it never retries an effect.
func (s *Service[A, D]) startRenewal(slot *Slot[A]) {
	ticks, stop := s.timers.Ticker(RenewalPeriod)
	s.runRenewal(slot, func(ctx context.Context) {
		defer stop()
		for {
			select {
			case <-ctx.Done():
				return
			case _, open := <-ticks:
				if !open || s.parts.Renew(ctx, slot.attachment) != nil {
					return
				}
			}
		}
	})
}

// runRenewal runs a slot's renewal in its own goroutine under a context of
// the backend lifetime. The slot's Close cancels it and waits for it to
// return; Shutdown does through that Close.
func (s *Service[A, D]) runRenewal(slot *Slot[A], run func(context.Context)) {
	ctx, cancel := context.WithCancel(s.lifetime)
	done := make(chan struct{})
	slot.renewalCancel, slot.renewalDone = cancel, done
	go func() {
		defer close(done)
		run(ctx)
	}()
}
