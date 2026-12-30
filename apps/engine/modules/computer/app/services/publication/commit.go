package publication

import (
	"context"
	"errors"
)

// CommitCommand names the starting fence and whether to activate it.
type CommitCommand struct {
	Fence    uint64
	Activate bool
}

// CommitResult reports the commit.
type CommitResult struct{}

// Commit holds the fence for the whole commit. When the fence is still the
// withdrawn, unexhausted nonzero revision the effect started from, it runs
// the installation under the root state gate and, for an admission, activates the
// fence unless a withdrawal is under way. Otherwise the known effect crossed a
// withdrawal, or never started from one: the root becomes unknown without a
// further fence step, nothing is installed and errCrossed is returned.
func (c committing) Commit(_ context.Context, cmd CommitCommand) (*CommitResult, error) {
	s := c.root
	s.fence.Lock()
	defer s.fence.Unlock()
	if !s.activation.Inactive(cmd.Fence) {
		s.state.Lock()
		s.unknown = true
		s.state.Unlock()
		return nil, errCrossed
	}
	s.state.Lock()
	if c.install != nil {
		c.install()
	}
	s.state.Unlock()
	if cmd.Activate && !s.activation.Withdrawing {
		s.activation.Active = true
	}
	return &CommitResult{}, nil
}

// committing binds installation to this effect alone.
type committing struct {
	root    *Service
	install func()
}

// errCrossed reports a Commit whose fence moved, was activated or was
// exhausted after the caller's known effect. The root is unknown from then
// on; the caller maps it to its own unknown outcome.
var errCrossed = errors.New("publication: fence crossed")
