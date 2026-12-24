package container

import (
	"context"
	"testing"

	mutationsvc "github.com/legrch/farol/apps/engine/modules/computer/app/services/mutation"
	mutationct "github.com/legrch/farol/apps/engine/modules/computer/contracts/mutation"
	connectordesktop "github.com/legrch/farol/apps/engine/modules/computer/desktop/connector"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/authority"
	wire "github.com/legrch/farol/gen/desktop/v1"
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
	s.root.mutations, err = SettingsMutations(s.root.held, s.root.root, s.root.operations, deps)
	if err != nil {
		t.Fatal(err)
	}
	endpoint.open(t, s, "open", in)
	return s, access, journal, native, in
}

func connectorWriteFixture() mutationct.ConnectorRequest {
	return mutationct.ConnectorRequest{WorkspaceID: "work", Operation: mutationct.Write{RelativePath: "note.md", Content: "new"}}
}

// mutate and observeMutation drive one connector mutation through the
// mutation service, as the desktop methods and the self-test steps do.
func (s *computerConnector) mutate(ctx context.Context, slot *connectordesktop.Slot, operation, call string, request mutationct.ConnectorRequest) (*mutationct.ConnectorResponse, error) {
	var command mutationsvc.ConnectorCommand
	mutationct.FillConnectorCommand(&command, request)
	return mutationct.ConnectorMutate(s.MutationConnector().Mutate(ctx, mutationsvc.MutateCommand{Slot: s.SlotPort(slot), OperationID: operation, CallID: call,
		Request: command}))
}
