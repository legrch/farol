package stop

import (
	"context"

	"github.com/legrch/farol/apps/engine/modules/computer/domain"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/journal"
)

// Begin produces the original durable stop_intent. Only first=true is a permit
// for the trusted native lifecycle owner to dispatch a SINGLE original Stop.
// If a reply is lost, the only subsequent operation is read-only observation.
func (o *Capability) Begin(ctx context.Context, proposed journal.StopRequest) (journal.StopEntry, bool, error) {
	if o == nil || o.store == nil || o.boot == nil || o.connector == nil ||
		ctx == nil || ctx.Err() != nil || o.scope.ProfileID == "" ||
		o.scope.OwnerID == "" || o.scope.ComputerID == "" ||
		o.scope.BackendGeneration == "" || o.scope.HostLifetimeID == "" {
		return journal.StopEntry{}, false, domain.ErrStopRefused
	}
	boot, err := o.boot.Current(ctx)
	if err != nil || ctx.Err() != nil {
		return journal.StopEntry{}, false, domain.ErrStopRefused
	}
	binding, err := o.connector.CurrentStopBinding(ctx)
	if err != nil || ctx.Err() != nil || binding.BackendGeneration != o.scope.BackendGeneration {
		return journal.StopEntry{}, false, domain.ErrStopRefused
	}
	// The generation the caller froze its settings over is not replaced: the
	// journal would refuse those settings once the connector is stopped.
	if proposed.ConnectorGeneration != "" && proposed.ConnectorGeneration != binding.ConnectorGeneration {
		return journal.StopEntry{}, false, domain.ErrStopRefused
	}
	// Host-owned current provenance is never accepted from a caller. Expected
	// Settings revisions/digests and policy remain frozen in the original
	// prepared command, with their separate sole-writer checks.
	proposed.ProfileID = o.scope.ProfileID
	proposed.OwnerID = o.scope.OwnerID
	proposed.ComputerID = o.scope.ComputerID
	proposed.BackendGeneration = o.scope.BackendGeneration
	proposed.HostLifetimeID = o.scope.HostLifetimeID
	proposed.BootUUID = boot
	proposed.RuntimeID = binding.RuntimeID
	proposed.ConnectorGeneration = binding.ConnectorGeneration
	proposed.BuildID = binding.BuildID
	if !journal.ValidStopRequest(proposed) {
		return journal.StopEntry{}, false, domain.ErrStopRefused
	}
	entry, first, err := o.store.BeginStop(ctx, proposed)
	if err != nil || !first {
		return entry, false, err
	}
	next := entry.Clone()
	next.Phase = journal.StopEffectIntent
	if err = o.store.AdvanceStop(ctx, proposed.OperationID, next); err != nil {
		return journal.StopEntry{}, false, err
	}
	if ctx.Err() != nil {
		return journal.StopEntry{}, false, domain.ErrStopUnknown
	}
	return next, true, nil
}
