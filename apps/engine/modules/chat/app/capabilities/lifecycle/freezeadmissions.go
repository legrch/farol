package lifecycle

import (
	"context"

	domainlifecycle "github.com/legrch/farol/apps/engine/modules/chat/domain/lifecycle"
)

// FreezeAdmissions is monotonic. In-flight effects may finish their original
// settlement; existing turns may finish/cancel, ACK, settle and release. New
// admission, reservation and Send are refused before any IO. There is no thaw.
func (s *Capability) FreezeAdmissions(ctx context.Context) error {
	if s == nil || ctx == nil {
		return domainlifecycle.Invalid
	}
	s.deps.Gate.Lock()
	defer s.deps.Gate.Unlock()
	if ctx.Err() != nil {
		return domainlifecycle.Cancelled
	}
	s.frozen = true
	if s.unknown {
		return domainlifecycle.Unsettled
	}
	return nil
}
