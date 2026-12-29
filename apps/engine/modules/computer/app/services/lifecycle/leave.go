package lifecycle

import "context"

type LeaveCommand struct {
	Member *Member
	// EffectsUnresolved keeps the member's marker as history.
	EffectsUnresolved bool
}

type LeaveResult struct{}

// Leave ends a member once; a second call answers as the first did. A departure
// that cannot be recorded keeps the lifetime held, so that no Stop is proven
// until the member's connection ends.
func (s *Service) Leave(_ context.Context, cmd LeaveCommand) (*LeaveResult, error) {
	member := cmd.Member
	member.turn <- struct{}{}
	defer func() { <-member.turn }()
	if !member.left {
		member.left, member.err = true, s.leave(member, cmd.EffectsUnresolved)
	}
	if member.err != nil {
		return nil, member.err
	}
	return &LeaveResult{}, nil
}
