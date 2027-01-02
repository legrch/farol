package lifecycle

import (
	"context"

	capabilityport "github.com/legrch/farol/apps/engine/modules/computer/app/ports/capability"
	"github.com/legrch/farol/apps/engine/modules/computer/domain"
)

// Leave ends a member once; a second call answers as the first did. A departure
// that cannot be recorded keeps the lifetime held, so that no Stop is proven
// until the member's connection ends.
func (s *Capability) Leave(_ context.Context, params capabilityport.LeaveParams) error {
	joined := params.Member
	effectsUnresolved := params.EffectsUnresolved

	member, ok := joined.(*member)
	if !ok {
		return domain.ErrLifecycleUnjoined
	}
	member.turn <- struct{}{}
	defer func() { <-member.turn }()
	if !member.left {
		member.left, member.err = true, s.leave(member, effectsUnresolved)
	}
	return member.err
}
