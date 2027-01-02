package publication

import (
	"context"

	capabilityport "github.com/legrch/farol/apps/engine/modules/task/app/ports/capability"
	"github.com/legrch/farol/apps/engine/modules/task/domain"
	"github.com/legrch/farol/apps/engine/modules/task/domain/task"
)

// Stopping is the selection that only stops, also beside a current route: that
// one may not pass its verification while the turn runs on. Where the remembered
// read gives none, or one that is refused, the shared server is looked for, and
// what was found is remembered for the next ask.
func (o Owners) Stopping(ctx context.Context, binding task.Binding) (*capabilityport.HandoffGrant, error) {
	// A remembered program may have been replaced since, as by an update: where
	// Codex can be looked for, what is remembered is checked before it is taken.
	if stop := o.stopOnly(ctx, binding); stop != nil && (o.Reach == nil || stop.Authority.Recheck(ctx, binding) == nil) {
		return stop, nil
	}
	if o.reach(ctx, binding) {
		if stop := o.stopOnly(ctx, binding); stop != nil {
			return stop, nil
		}
	}
	return nil, domain.ErrUnavailable
}
