package lifecycle

import "context"

type DropCommand struct{ Member *Member }

type DropResult struct{}

// Drop is a member whose connection ended with every call of it returned. One
// that did not leave leaves its marker as history. It runs nothing any more, so
// its hold on the lifetime goes whatever could or could not be recorded.
func (s *Service) Drop(_ context.Context, cmd DropCommand) (*DropResult, error) {
	member := cmd.Member
	member.turn <- struct{}{}
	defer func() { <-member.turn }()
	if !member.left {
		member.left, member.err = true, s.leave(member, true)
	}
	if err := released(nil, member.lock); err != nil {
		return nil, err
	}
	return &DropResult{}, nil
}
