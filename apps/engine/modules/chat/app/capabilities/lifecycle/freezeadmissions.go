package lifecycle

import (
	"context"

	"github.com/legrch/farol/apps/engine/modules/chat/domain"
)

// FreezeAdmissions is monotonic. In-flight effects may finish their original
// settlement; existing turns may finish/cancel, ACK, settle and release. New
// admission, reservation and Send are refused before any IO. There is no thaw.
func (s *Capability) FreezeAdmissions(ctx context.Context) error {
	if s == nil || ctx == nil {
		return domain.ErrLifecycleInvalid
	}
	s.deps.Gate.Lock()
	defer s.deps.Gate.Unlock()
	if ctx.Err() != nil {
		return domain.ErrLifecycleCancelled
	}
	s.frozen = true
	if s.unknown {
		return domain.ErrLifecycleUnsettled
	}
	return nil
}
