package handoff

import (
	"context"
)

func (r *Repo) FenceHandoffs(ctx context.Context) error {
	if r == nil || r.owner == nil || ctx == nil {
		return fail(Invalid, false)
	}
	s := r.owner
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.closed {
		return fail(Unknown, true)
	}
	if !s.poisoned {
		s.poisoned = true
		s.fenceErr = s.disk.poison()
	}
	return s.fenceErr
}
