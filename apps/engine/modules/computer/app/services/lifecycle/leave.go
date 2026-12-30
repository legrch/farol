package lifecycle

import "context"

// Membership binds a departure to the member admitted by the service.
type Membership struct {
	service *Service
	member  *Member
}

func ForMember(s *Service, member *Member) Membership {
	return Membership{service: s, member: member}
}

type LeaveCommand struct {
	// EffectsUnresolved keeps the member's marker as history.
	EffectsUnresolved bool
}

type LeaveResult struct{}

// Leave ends a member once; a second call answers as the first did. A departure
// that cannot be recorded keeps the lifetime held, so that no Stop is proven
// until the member's connection ends.
func (on Membership) Leave(_ context.Context, cmd LeaveCommand) (*LeaveResult, error) {
	member := on.member
	member.turn <- struct{}{}
	defer func() { <-member.turn }()
	if !member.left {
		member.left, member.err = true, on.service.leave(member, cmd.EffectsUnresolved)
	}
	if member.err != nil {
		return nil, member.err
	}
	return &LeaveResult{}, nil
}
