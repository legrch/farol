package stop

import (
	"context"

	capabilityport "github.com/legrch/farol/apps/engine/modules/computer/app/ports/capability"
	"github.com/legrch/farol/apps/engine/modules/computer/domain"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/journal"
)

// Begin produces the original durable stop_intent. Only first=true is a permit
// for the trusted native lifecycle owner to dispatch a SINGLE original Stop.
// If a reply is lost, the only subsequent operation is read-only observation.
func (o *Capability) Begin(ctx context.Context, proposed journal.StopRequest) (*capabilityport.OriginalStopBeginResult, error) {
	if o == nil || o.store == nil || o.boot == nil || o.connector == nil ||
		ctx == nil || ctx.Err() != nil || o.scope.ProfileID == "" ||
		o.scope.OwnerID == "" || o.scope.ComputerID == "" ||
		o.scope.BackendGeneration == "" || o.scope.HostLifetimeID == "" {
		return nil, domain.ErrStopRefused
	}
	boot, err := o.boot.Current(ctx)
	if err != nil || ctx.Err() != nil {
		return nil, domain.ErrStopRefused
	}
	binding, err := o.connector.CurrentStopBinding(ctx)
	if err != nil || ctx.Err() != nil || binding.BackendGeneration != o.scope.BackendGeneration {
		return nil, domain.ErrStopRefused
	}
	// The generation the caller froze its settings over is not replaced: the
	// journal would refuse those settings once the connector is stopped.
	if proposed.ConnectorGeneration != "" && proposed.ConnectorGeneration != binding.ConnectorGeneration {
		return nil, domain.ErrStopRefused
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
		return nil, domain.ErrStopRefused
	}
	entry, first, err := o.store.BeginStop(ctx, proposed)
	if err != nil {
		return nil, err
	}
	if !first {
		return &capabilityport.OriginalStopBeginResult{
			Entry: entry,
		}, nil
	}
	next := entry.Clone()
	next.Phase = journal.StopEffectIntent
	if err = o.store.AdvanceStop(ctx, proposed.OperationID, next); err != nil {
		return nil, err
	}
	if ctx.Err() != nil {
		return nil, domain.ErrStopUnknown
	}
	return &capabilityport.OriginalStopBeginResult{
		Entry: next,
		First: true,
	}, nil
}
