package fence

import (
	"context"

	domain "github.com/legrch/farol/apps/engine/modules/computer/domain/fence"
)

// Raise fences execution for one operation. An unknown outcome counts as
// raised. The wait for the right to raise ends with the caller's context, as
// nothing is written yet; from then on the work is finished whatever the caller
// does.
func (s *Capability) Raise(ctx context.Context, operation domain.Operation) error {
	return s.raise(ctx, operation)
}
