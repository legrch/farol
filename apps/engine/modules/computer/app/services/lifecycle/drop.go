package lifecycle

import "context"

type DropCommand struct{}

type DropResult struct{}

// Drop is a member whose connection ended with every call of it returned. One
// that did not leave leaves its marker as history. It runs nothing any more, so
// its hold on the lifetime goes whatever could or could not be recorded.
func (on Membership) Drop(_ context.Context, _ DropCommand) (*DropResult, error) {
	member := on.member
	member.turn <- struct{}{}
	defer func() { <-member.turn }()
	if !member.left {
		member.left, member.err = true, on.service.leave(member, true)
	}
	if err := released(nil, member.lock); err != nil {
		return nil, err
	}
	return &DropResult{}, nil
}
