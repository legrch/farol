package access

import (
	"context"

	"github.com/legrch/farol/apps/engine/modules/computer/infra/repos/access/internal/disk"
	"github.com/legrch/farol/apps/engine/modules/computer/infra/repos/access/internal/document"
)

// ForgetReleasedStop drops the released Stop: the owner has connected over what
// it left, so no later start asks him again. Nothing of it is acknowledged or
// repeated.
func (s *Repo) ForgetReleasedStop(ctx context.Context) error {
	s.mutex.Lock()
	defer s.mutex.Unlock()
	if err := s.checkStorage(ctx); err != nil {
		return err
	}
	next, held := s.stops.WithoutReleased()
	if !held {
		return nil
	}
	raw, err := document.EncodeStopLedger(s.binding, next)
	if err != nil {
		return err
	}
	if err = s.disk.UpdateStopLedger(raw, s.stopLedgerDigest); err != nil {
		s.poisoned = true
		return err
	}
	s.stops, s.stopLedgerDigest = next, disk.Digest(raw)
	return nil
}
