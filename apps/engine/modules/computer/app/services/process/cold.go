package process

import (
	"context"

	"github.com/legrch/farol/apps/engine/modules/computer/app/ports/client"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/mutation"
)

// cold looks up a stored result. It belongs only to an already admitted
// qualified root lifetime whose original operation is absent. No disk result
// can clear a retained owner, claim a new operation, renew its execution,
// settle retirement, or reconstruct a child. The fixed original seal selects
// the physical workspace; a request supplies no roots or callbacks.
func (c *Connector) cold(ctx context.Context, lease *ReadLease, query ReadQuery) (*ReadResult, error) {
	request := query.Request
	if !c.ready() || lease == nil || ctx == nil || c.d.Observe == nil ||
		!c.valid(query.OperationID) || !c.valid(request.Handle) || !request.valid(true) {
		return nil, refuse("PROCESS_INPUT_INVALID")
	}
	operation := query.OperationID
	current := c.guard(lease, operation, nil)
	// Gate internal journal IO by the current authenticated READ lifetime.
	// Full original-path and fresh physical authority checks follow the sealed
	// load, before any output or retained metadata may leave the root.
	if err := current.check(ctx); err != nil {
		return nil, err
	}
	scope := lease.ConnectorScope()
	identity := mutation.Identity{Scope: mutation.ScopeConnector, OperationID: operation,
		OwnerID: scope.OwnerID, ProfileID: scope.Host.ProfileID, ComputerID: scope.ComputerID}
	result, err := c.d.Journal.LoadProcessTerminal(ctx, identity)
	if currentErr := current.check(ctx); currentErr != nil {
		return nil, currentErr
	}
	if err != nil {
		return nil, uncertain()
	}
	if result == nil {
		return nil, refuse("PROCESS_RESULT_UNAVAILABLE")
	}
	if !ValidTerminalResult(*result) || result.Intent.OperationID != operation ||
		result.Scope.OwnerID != identity.OwnerID || result.Scope.Host.ProfileID != identity.ProfileID || result.Scope.ComputerID != identity.ComputerID {
		return nil, uncertain()
	}
	if !result.Scope.BelongsTo(scope.ConnectionID) {
		return nil, refuse("PROCESS_RESULT_UNAVAILABLE")
	}
	var workspace client.ObservationWorkspace
	if !result.Intent.Seal.Full {
		workspace, err = c.d.Observe(result.Intent.Seal)
		if err != nil || workspace == nil {
			return nil, refuse("PROCESS_UNAVAILABLE")
		}
	}
	reader, err := newRetainedObserver(*result, current, workspace, c.d.Clock)
	if err != nil {
		return nil, err
	}
	return observed(reader.Read(ctx, request))
}
