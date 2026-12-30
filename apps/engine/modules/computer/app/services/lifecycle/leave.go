package lifecycle

import "context"

type LeaveCommand struct {
	// EffectsUnresolved keeps the member's marker as history.
	EffectsUnresolved bool
}

type LeaveResult struct{}

// Leave ends a member once; a second call answers as the first did. A departure
// that cannot be recorded keeps the lifetime held, so that no Stop is proven
// until the member's connection ends.
func (on departure) Leave(_ context.Context, cmd LeaveCommand) (*LeaveResult, error) {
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

// departure binds a departure to the member admitted by the service.
type departure struct {
	service *Service
	member  *Member
}

func ForMember(s *Service, member *Member) departure {
	return departure{service: s, member: member}
}
