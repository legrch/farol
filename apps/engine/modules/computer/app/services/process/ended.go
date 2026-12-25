package process

import (
	"context"
	"errors"

	"github.com/legrch/farol/apps/engine/modules/computer/app/ports/repo"
)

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
		if !known && !service.over() {
			return &EndedResult{}, nil
		}
	}
	return &EndedResult{Ended: true}, nil
}

// over reports that no child of this engine runs: it told its end, or there was
// none. What a lost answer to the start left is not known.
func (s *Service) over() bool {
	s.gate.Lock()
	defer s.gate.Unlock()
	if !s.spawning {
		return true
	}
	if s.started {
		return s.completed
	}
	var refused *Failure
	return errors.As(s.refusal, &refused) && !refused.Unknown
}
