package access

import (
	"context"

	"github.com/legrch/farol/apps/engine/modules/computer/domain"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/journal"
)

// ObserveOriginalStop returns only the original protected phase. It cannot
// issue a fresh effect permit or fabricate historical delivery after restart.
func (s *Repo) ObserveOriginalStop(ctx context.Context, id string) (journal.StopEntry, error) {
	s.mutex.Lock()
	defer s.mutex.Unlock()
	if err := s.checkStorage(ctx); err != nil {
		return journal.StopEntry{}, err
	}
	entry, ok := s.stops.Find(id)
	if !ok {
		return journal.StopEntry{}, domain.ErrStopRefused
	}
	return entry, nil
}

// ObserveStopLedger is the ledger, and beside an error what was last known of
// it: nothing may be admitted on that, it only says why something is refused.
func (s *Repo) ObserveStopLedger(ctx context.Context) (journal.StopLedger, error) {
	s.mutex.Lock()
	defer s.mutex.Unlock()
	err := s.checkStorage(ctx)
	return s.stops.Clone(), err
}
