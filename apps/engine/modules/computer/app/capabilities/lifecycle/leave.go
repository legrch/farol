package lifecycle

import (
	"context"

	"github.com/legrch/farol/apps/engine/modules/computer/app/ports/capability"
	domain "github.com/legrch/farol/apps/engine/modules/computer/domain/lifecycle"
)

// Leave ends a member once; a second call answers as the first did. A departure
// that cannot be recorded keeps the lifetime held, so that no Stop is proven
// until the member's connection ends.
func (s *Capability) Leave(_ context.Context, joined capability.LaunchMember, effectsUnresolved bool) error {
	member, ok := joined.(*member)
	if !ok {
		return domain.ErrUnjoined
	}
	member.turn <- struct{}{}
	defer func() { <-member.turn }()
	if !member.left {
		member.left, member.err = true, s.leave(member, effectsUnresolved)
	}
	return member.err
}
