package lifecycle

import (
	"context"
)

// WaitForStop answers once no member lives and no shell command is unproven. It
// does not confirm the Stop: its tunnel may still be running.
func (s *Capability) WaitForStop(ctx context.Context) error {
	return s.proven(ctx, 0, nil)
}
