package container

import (
	"context"
	"testing"

	wire "github.com/legrch/farol/gen/desktop/v1"
	mutationsvc "github.com/legrch/farol/modules/computer/app/services/mutation"
	mutationct "github.com/legrch/farol/modules/computer/contracts/mutation"
	connectordesktop "github.com/legrch/farol/modules/computer/desktop/connector"
	"github.com/legrch/farol/modules/computer/domain/authority"
)

func connectorMutationFixture(t *testing.T) (*computerConnector, *connectorJournalFixture, *chatMutationJournal, *chatMutationNative, wire.ComputerConnectorOpen) {
	t.Helper()
	s, access, _, endpoint, in := newConnectorFixture(t)
	access.approval.Capabilities = []authority.Capability{authority.List, authority.Read, authority.Write}
	access.approval.Workspaces[0].Access = authority.WriteAccess
	access.PutApproval(access.approval)
	s.root.known().Approval = access.approval.Clone()
	deps, journal, native := chatMutationDependencies()
	var err error
	s.root.mutations, err = settingsMutations(s.root, deps)
	if err != nil {
		t.Fatal(err)
	}
	endpoint.open(t, s, "open", in)
	return s, access, journal, native, in
}

func connectorWriteFixture() mutationct.ConnectorRequest {
	return mutationct.ConnectorRequest{WorkspaceID: "work", Operation: mutationct.Write{RelativePath: "note.md", Content: "new"}}
}

// reconnectMutationFixture closes the endpoint's current slot and opens the
// next one, returning the reopen's wire result.
func reconnectMutationFixture(t *testing.T, s *computerConnector, in wire.ComputerConnectorOpen) *wire.ComputerConnectorOpened {
	t.Helper()
	endpoint := connectorEndpointOf(t, s)
	if _, err := s.Close(context.Background(), "close", wire.ComputerConnectorClose{Binding: endpoint.current(t).Endpoint.Binding}); err != nil {
		t.Fatal(err)
	}
	in.RuntimeId = "next-runtime"
	in.ConnectorGeneration = "9007199254740994"
	return endpoint.open(t, s, "reopen", in)
}

// mutate and observeMutation drive one connector mutation through the
// mutation service, as the desktop methods and the self-test steps do.
func (s *computerConnector) mutate(ctx context.Context, slot *connectordesktop.Slot, operation, call string, request mutationct.ConnectorRequest) (*mutationct.ConnectorResponse, error) {
	var command mutationsvc.ConnectorCommand
	mutationct.FillConnectorCommand(&command, request)
	return mutationct.ConnectorMutate(s.MutationConnector().Mutate(ctx, mutationsvc.MutateCommand{Slot: s.SlotPort(slot), OperationID: operation, CallID: call,
		Request: command}))
}

func (s *computerConnector) observeMutation(ctx context.Context, slot *connectordesktop.Slot, operation string, request mutationct.ConnectorObservation) (*mutationct.ConnectorResponse, error) {
	return mutationct.ConnectorObserve(s.MutationConnector().Observe(ctx, mutationsvc.ObserveQuery{Slot: s.SlotPort(slot), OperationID: operation, Request: mutationsvc.ConnectorObservation(request)}))
}
