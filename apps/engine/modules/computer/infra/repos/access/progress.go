package access

import (
	"context"

	"github.com/legrch/farol/apps/engine/modules/computer/domain"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/journal"
	"github.com/legrch/farol/apps/engine/modules/computer/infra/repos/access/internal/disk"
	"github.com/legrch/farol/apps/engine/modules/computer/infra/repos/access/internal/document"
)

// AdvanceStop is the protected Go-side original-phase publication. A future
// trusted composition layer must validate each native/Settings original ACK
// against its effect owner; this low-level repository is not an RPC handler.
func (s *Repo) AdvanceStop(ctx context.Context, id string, next journal.StopEntry) error {
	s.mutex.Lock()
	defer s.mutex.Unlock()
	if err := s.checkStorage(ctx); err != nil {
		if ctx != nil && ctx.Err() != nil && s.activeStopID == id {
			s.activeStopID = ""
			s.poisoned = true
		}
		return err
	}
	// A retained phase is observation-only after restart or a repeated Begin.
	// The right to advance belongs exclusively to the successful first BeginStop
	// of this store lifetime. Visible identical protected bytes cannot mint it.
	if !s.stopPresent || s.activeStopID != id {
		return domain.ErrStopRefused
	}
	updated, err := s.stops.Update(id, next)
	if err != nil {
		return err
	}
	raw, err := document.EncodeStopLedger(s.binding, updated)
	if err != nil {
		return err
	}
	if err = s.disk.UpdateStopLedger(raw, s.stopLedgerDigest); err != nil {
		s.activeStopID = ""
		s.poisoned = true
		return err
	}
	s.stops, s.stopLedgerDigest = updated, disk.Digest(raw)
	if ctx.Err() != nil {
		s.activeStopID = ""
		s.poisoned = true
		return domain.ErrStopUnknown
	}
	if next.Terminal() || next.Phase == journal.StopUnresolved {
		s.activeStopID = ""
	}
	return nil
}
