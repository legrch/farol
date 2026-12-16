package boot

import (
	"context"
	"errors"

	selftestsvc "github.com/legrch/farol/modules/computer/app/services/selftest"
	workspacect "github.com/legrch/farol/modules/computer/contracts/workspace"
	connectordomain "github.com/legrch/farol/modules/computer/domain/connector"
)

// selfTestOrigin is where a durable parent was selected: the identity of the
// connector slot pointer and the publication it was selected under.
type selfTestOrigin struct {
	slot        *connectorSlot
	publication connectordomain.Publication
}

// selectSelfTest retains the original in-memory owner across duplicate IPC
// calls through the self-test service's bounded registry. It never turns a
// lost admission into a new execution.
func (s *computerConnector) selectSelfTest(ctx context.Context, slot *connectorSlot, workspace, operation string, publication connectordomain.Publication) (*selftestsvc.Execution, error) {
	selected, err := s.newConnectorSelfTest(ctx, slot, workspace, operation, publication)
	if err != nil {
		return nil, err
	}
	out, err := s.mutations.selftest.SelectExecution(ctx, selftestsvc.SelectExecutionCommand{Execution: selected})
	if errors.Is(err, selftestsvc.ErrConflict) {
		return nil, mutationInvalid()
	}
	if err != nil {
		return nil, workspacect.StoreUnavailable()
	}
	return out.Execution, nil
}

// Only the owner created by this process's original reservation can consume
// the in-memory permit. A new factory selection never reconstructs it.
func (s *computerConnector) reservedSelfTest(slot *connectorSlot, workspace, operation string, publication connectordomain.Publication) (*selftestsvc.Execution, error) {
	if s == nil || slot == nil || slot.Attachment().guard == nil || slot.Publication() != publication {
		return nil, mutationInvalid()
	}
	if s.mutations == nil {
		return nil, workspacect.StoreUnavailable()
	}
	out, err := s.mutations.selftest.ReservedExecution(context.Background(), selftestsvc.ReservedExecutionQuery{OperationID: operation, Workspace: workspace, Generation: publication.Generation, Origin: selfTestOrigin{slot: slot, publication: publication}})
	if err != nil {
		return nil, workspacect.StoreUnavailable()
	}
	return out.Execution, nil
}
