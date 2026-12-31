package lifecycle

import (
	"context"

	domainlifecycle "github.com/legrch/farol/apps/engine/modules/chat/domain/lifecycle"
)

// FreezeAdmissionsCommand takes nothing: the freeze covers the whole owner.
type FreezeAdmissionsCommand struct{}

type FreezeAdmissionsResult struct{}

// FreezeAdmissions is monotonic. In-flight effects may finish their original
// settlement; existing turns may finish/cancel, ACK, settle and release. New
// admission, reservation and Send are refused before any IO. There is no thaw.
func (s *Capability) FreezeAdmissions(ctx context.Context, _ FreezeAdmissionsCommand) (*FreezeAdmissionsResult, error) {
	if s == nil || ctx == nil {
		return nil, domainlifecycle.Invalid
	}
	s.deps.Gate.Lock()
	defer s.deps.Gate.Unlock()
	if ctx.Err() != nil {
		return nil, domainlifecycle.Cancelled
	}
	s.frozen = true
	if s.unknown {
		return nil, domainlifecycle.Unsettled
	}
	return &FreezeAdmissionsResult{}, nil
}
