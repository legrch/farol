package lifecycle

import "context"

type EndCommand struct{}

type EndResult struct{}

// End is a connection that is gone, with every call of it returned. One that
// did not leave, or whose departure was not recorded, is a member that crashed:
// its marker stays as history and its hold on the lifetime goes.
func (c *Service) End(context.Context, EndCommand) (*EndResult, error) {
	c.deps.Gate.Lock()
	defer c.deps.Gate.Unlock()
	if c.member == nil {
		return &EndResult{}, nil
	}
	c.left = true
	// There is no caller left to tell.
	_ = c.deps.Root.Drop(context.Background(), c.member)
	return &EndResult{}, nil
}
