package access

import (
	"context"

	"github.com/legrch/farol/apps/engine/modules/computer/domain"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/journal"
	"github.com/legrch/farol/apps/engine/modules/computer/infra/repos/access/internal/disk"
)

// BeginStop admits only the original parent. The FIRST durable witness and
// admission record both finish readback before returning first=true. Existing
// identity is strictly observational; competing requests cannot dispatch.
func (s *Repo) BeginStop(ctx context.Context, request journal.StopRequest) (journal.StopEntry, bool, error) {
	s.mutex.Lock()
	defer s.mutex.Unlock()
	if err := s.checkStorage(ctx); err != nil {
		return journal.StopEntry{}, false, err
	}
	if request.ProfileID != s.binding.ProfileID || request.OwnerID != s.binding.OwnerID ||
		request.ComputerID != s.binding.ComputerID || !journal.ValidStopRequest(request) {
		return journal.StopEntry{}, false, domain.ErrStopRefused
	}
	if previous, ok := s.stops.Find(request.OperationID); ok {
		if previous.Request != request {
			return journal.StopEntry{}, false, domain.ErrStopRefused
		}
		return previous, false, nil
	}
	// Even though the prerequisite is independently owned, a current or
	// unresolved C4 transition may not acquire another Stop parent.
	if s.transitionRestricted() {
		return journal.StopEntry{}, false, domain.ErrStopPending
	}
	next, raw, err := s.admission(request)
	if err != nil {
		return journal.StopEntry{}, false, err
	}
	if !s.stopPresent {
		err = s.disk.BeginStopLedger(raw)
	} else {
		err = s.disk.UpdateStopLedger(raw, s.stopLedgerDigest)
	}
	if err != nil {
		s.poisoned = true
		return journal.StopEntry{}, false, err
	}
	s.stops, s.stopLedgerDigest, s.stopPresent = next, disk.Digest(raw), true
	if ctx.Err() != nil {
		// A late confirmed publication after cancellation is not permission
		// to start Stop; retain the original fenced record on disk.
		s.poisoned = true
		return journal.StopEntry{}, false, domain.ErrStopUnknown
	}
	// Only this confirmed first admission in this store lifetime holds the
	// ephemeral right to advance the original. Neither restore nor duplicate
	// BeginStop, a matching visible digest, or a terminal certificate grants it.
	s.activeStopID = request.OperationID
	s.stopWithdrawn = false
	entry, _ := next.Find(request.OperationID)
	return entry, true, nil
}
