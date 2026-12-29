package publication

import (
	"context"
	"errors"
)

// CommitCommand installs the result of one known publication or admission
// at the fence revision it started from. Install runs with the fence and
// the root state gates held and must not take either; Activate activates
// the fence after it.
type CommitCommand struct {
	Fence    uint64
	Activate bool
	Install  func()
}

// CommitResult reports the commit.
type CommitResult struct{}

// Commit holds the fence for the whole commit. When the fence is still the
// withdrawn, unexhausted nonzero revision the effect started from, it runs
// Install under the root state gate and, for an admission, activates the
// fence unless a withdrawal is under way. Otherwise the known effect crossed a
// withdrawal, or never started from one: the root becomes unknown without a
// further fence step, nothing is installed and ErrCrossed is returned.
func (s *Service) Commit(_ context.Context, cmd CommitCommand) (*CommitResult, error) {
	s.fence.Lock()
	defer s.fence.Unlock()
	if s.active || s.exhausted || cmd.Fence == 0 || s.revision != cmd.Fence {
		s.state.Lock()
		s.unknown = true
		s.state.Unlock()
		return nil, ErrCrossed
	}
	s.state.Lock()
	if cmd.Install != nil {
		cmd.Install()
	}
	s.state.Unlock()
	if cmd.Activate && !s.withdrawing {
		s.active = true
	}
	return &CommitResult{}, nil
}

// ErrCrossed reports a Commit whose fence moved, was activated or was
// exhausted after the caller's known effect. The root is unknown from then
// on; the caller maps it to its own unknown outcome.
var ErrCrossed = errors.New("publication: fence crossed")
