package process

import (
	"context"
	"errors"

	"github.com/legrch/farol/apps/engine/modules/computer/app/ports/repo"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/ledger"
)

// DrainCommand drains the connector processes for retirement.
type DrainCommand struct{}

// DrainResult is a drained ledger.
type DrainResult struct{}

// Drain stops further process admissions, then awaits existing preservation
// attempts before the journal's final freeze verdict. It neither retries a
// publication nor signals a process. A running or unknown execution owner or
// lost ACK remains a failed retirement, even if later disk bytes look
// complete. Known supervisor exit preserves its result but cannot settle
// unverified group cleanup. A published result is never rewritten to
// manufacture settlement. Without a ledger there is nothing to drain.
func (c *Connector) Drain(ctx context.Context, _ DrainCommand) (*DrainResult, error) {
	if c == nil || c.d.Ledger == nil {
		return &DrainResult{}, nil
	}
	fence := func() error {
		var err error
		c.d.Ledger.With(func(held repo.LedgerHeld[*Attempt]) {
			held.State().Frozen = true
			if held.State().Retired == nil {
				held.State().Retired = c.retirement()
			}
			err = held.State().Retired
		})
		return err
	}
	var retired error
	fenced := false
	var pending []<-chan struct{}
	c.d.Ledger.With(func(held repo.LedgerHeld[*Attempt]) {
		if retired = held.State().Retired; retired != nil {
			return
		}
		held.State().Draining = true
		for _, p := range held.Attempts() {
			if p.collectionDone == nil {
				fenced = true
				return
			}
			pending = append(pending, p.collectionDone)
		}
	})
	switch {
	case retired != nil:
		return nil, retired
	case fenced || ctx == nil || ctx.Err() != nil:
		return nil, fence()
	}
	for _, done := range pending {
		select {
		case <-done:
		case <-ctx.Done():
			return nil, fence()
		}
	}
	c.d.Ledger.With(func(held repo.LedgerHeld[*Attempt]) {
		for id, p := range held.Attempts() {
			if held.Entry(id).Phase != ledger.Settled || p.collectionErr != nil || p.cancelling || p.cancelUnknown {
				fenced = true
				return
			}
		}
	})
	if fenced {
		return nil, fence()
	}
	return &DrainResult{}, nil
}

// retirement is the refusal a failed drain leaves on the ledger.
func (c *Connector) retirement() error {
	if c.d.Retirement == nil {
		return uncertain()
	}
	return c.d.Retirement()
}

// EndedQuery asks whether every command started here has ended. Wait waits for
// that until the context is over; without it the answer is about this moment.
type EndedQuery struct{ Wait bool }

// EndedResult is false also where the end of one is not known.
type EndedResult struct{ Ended bool }

// Ended signals no command and changes nothing. A command ends by itself, by a
// cancel, or because it lost its authority.
func (c *Connector) Ended(ctx context.Context, query EndedQuery) (*EndedResult, error) {
	if c == nil || c.d.Ledger == nil {
		return &EndedResult{Ended: true}, nil
	}
	var started []*Attempt
	c.d.Ledger.With(func(held repo.LedgerHeld[*Attempt]) {
		for _, p := range held.Attempts() {
			started = append(started, p)
		}
	})
	for _, p := range started {
		if p.collectionDone == nil {
			return &EndedResult{}, nil
		}
		select {
		case <-p.collectionDone:
			continue
		default:
		}
		if !query.Wait {
			return &EndedResult{}, nil
		}
		select {
		case <-p.collectionDone:
		case <-ctx.Done():
			return &EndedResult{}, nil
		}
	}
	for _, p := range started {
		var service *Service
		known := false
		c.d.Ledger.With(func(repo.LedgerHeld[*Attempt]) {
			service, known = p.service, p.result != nil || p.service == nil
		})
		if !known && !service.over(ctx) {
			return &EndedResult{}, nil
		}
	}
	return &EndedResult{Ended: true}, nil
}

// over reports that no child of this engine runs: it shows its end now, or there
// was none. What a lost answer to the start left is not known.
//
// completed is no such end: it is the notification alone, which also comes where
// the supervisor left processes. Nor is uncertain the opposite: a read or a cancel
// that failed once sets it for good. So the retained child is asked for the facts
// that a capture asks for. It answers from memory, also after ctx is over.
func (s *Service) over(ctx context.Context) bool {
	s.gate.Lock()
	if !s.started {
		defer s.gate.Unlock()
		var refused *Failure
		return !s.spawning || errors.As(s.refusal, &refused) && !refused.Unknown
	}
	child, handle := s.child, s.handle
	s.gate.Unlock()
	observed, err := child.Read(context.WithoutCancel(ctx), Window{})
	return err == nil && validObservation(observed, handle, Window{}) && observed.Completed() != Unknown
}
