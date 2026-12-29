package process

import (
	"context"

	"github.com/legrch/farol/apps/engine/modules/computer/domain/mutation"
)

// ColdQuery reads the stored original result of an operation this root
// holds no record of, through an already admitted READ lease.
type ColdQuery struct {
	Lease       *ReadLease
	OperationID string
	Request     OutputCommand
}

// Cold looks up a stored result. It belongs only to an already admitted
// qualified root lifetime whose original operation is absent. No disk result
// can clear a retained owner, claim a new operation, renew its execution,
// settle retirement, or reconstruct a child. The fixed original seal selects
// the physical workspace; a request supplies no roots or callbacks.
func (c *Connector) Cold(ctx context.Context, query ColdQuery) (*ReadResult, error) {
	request := query.Request
	if !c.ready() || query.Lease == nil || ctx == nil || c.d.Observe == nil ||
		!c.valid(query.OperationID) || !c.valid(request.Handle) || request.StdoutOffset > MaximumOutput || request.StderrOffset > MaximumOutput {
		return nil, refuse("PROCESS_INPUT_INVALID")
	}
	operation := query.OperationID
	current := &guard{ReadLease: query.Lease, c: c, operation: operation}
	// Gate internal journal IO by the current authenticated READ lifetime.
	// Full original-path and fresh physical authority checks follow the sealed
	// load, before any output or retained metadata may leave the root.
	if err := current.check(ctx); err != nil {
		return nil, err
	}
	scope := query.Lease.ConnectorScope()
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
	workspace, err := c.d.Observe(result.Intent.Seal)
	if err != nil || workspace == nil {
		return nil, refuse("PROCESS_UNAVAILABLE")
	}
	reader, err := newRetainedObserver(*result, current, workspace, c.d.Clock)
	if err != nil {
		return nil, err
	}
	return observed(reader.Read(ctx, request))
}
