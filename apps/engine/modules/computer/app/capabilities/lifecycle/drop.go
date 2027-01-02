package lifecycle

import (
	"context"

	capabilityport "github.com/legrch/farol/apps/engine/modules/computer/app/ports/capability"
	"github.com/legrch/farol/apps/engine/modules/computer/domain"
)

// Drop is a member whose connection ended with every call of it returned. One
// that did not leave leaves its marker as history. It runs nothing any more, so
// its hold on the lifetime goes whatever could or could not be recorded.
func (s *Capability) Drop(_ context.Context, joined capabilityport.LaunchMember) error {
	member, ok := joined.(*member)
	if !ok {
		return domain.ErrLifecycleUnjoined
	}
	member.turn <- struct{}{}
	defer func() { <-member.turn }()
	if !member.left {
		member.left, member.err = true, s.leave(member, true)
	}
	return released(nil, member.lock)
}
