package computerroot_test

import (
	"context"
	"strings"
	"testing"

	"github.com/legrch/farol/apps/engine/modules/computer/domain/authority"
	capabilityport "github.com/legrch/farol/apps/engine/modules/task/app/ports/capability"
	handoffsvc "github.com/legrch/farol/apps/engine/modules/task/app/services/handoff"
	"github.com/legrch/farol/apps/engine/modules/task/domain/task"
	wire "github.com/legrch/farol/gen/desktop/v1"
)

// The slot a connector lends to the handoff: a read lease holds while the
// approval does, and there is no write lease where nothing can write, whatever
// the approval allows.
func TestTheHandoffsSlotWritesOnlyWithAWriterAndReadsOnlyWhileApproved(t *testing.T) {
	in := connectorComposition(t)
	approval := in.store.approval.Clone()
	approval.Capabilities = []authority.Capability{authority.List, authority.Read, authority.Write}
	approval.Workspaces[0].Access = authority.WriteAccess
	in.store.approval = approval
	in.store.PutApproval(approval)
	in.publish = in.held.approve(approval)
	var slot capabilityport.HandoffSlot
	in.handoff = func(lent capabilityport.HandoffSlot) *handoffsvc.Service {
		slot = lent
		return nil
	}
	s := &computerConnector{
		Connector: in.composed(t),
		root:      in.held,
	}
	ctx := context.Background()
	if _, err := s.Open(ctx, "connector-open", wire.ComputerConnectorOpen{
		Publication:         in.publish,
		RuntimeId:           "runtime",
		ConnectorGeneration: "1",
		LaunchDigest:        strings.Repeat("b", 64),
	}); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if err := s.Shutdown(); err != nil {
			t.Error(err)
		}
	})
	if slot.Client != task.ChatGPT {
		t.Fatal("unexpected handoff client", slot.Client)
	}
	read, err := slot.Access.LendRead(ctx)
	if err != nil || read.Current(ctx) != nil || slot.Access.Published(ctx) != nil {
		t.Fatal("an approved slot does not read", err)
	}
	if _, err := slot.Access.LendWrite(ctx); err == nil {
		t.Fatal("a write lease without a writer")
	}
	revoked := approval.Clone()
	revoked.Generation++
	revoked.Commands = authority.NoCommands
	in.store.approval = revoked
	in.store.PutApproval(revoked)
	if read.Current(ctx) == nil {
		t.Fatal("the read lease outlived the approval")
	}
}
