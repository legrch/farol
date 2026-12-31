package computerroot_test

import (
	"context"
	"errors"
	"strings"
	"testing"

	"github.com/legrch/farol/apps/engine/boot/container"
	"github.com/legrch/farol/apps/engine/modules/computer/app/capabilities/execution"
	"github.com/legrch/farol/apps/engine/modules/computer/app/capabilities/session"
	computercapability "github.com/legrch/farol/apps/engine/modules/computer/app/ports/capability"
	computerclient "github.com/legrch/farol/apps/engine/modules/computer/app/ports/client"
	mutationsvc "github.com/legrch/farol/apps/engine/modules/computer/app/services/mutation"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/authority"
	connectordomain "github.com/legrch/farol/apps/engine/modules/computer/domain/connector"
	connectorwire "github.com/legrch/farol/apps/engine/modules/computer/domain/connector/wire"
	accessrepo "github.com/legrch/farol/apps/engine/modules/computer/infra/repos/access"
	wire "github.com/legrch/farol/gen/desktop/v1"
	"github.com/legrch/farol/pkg/envelope"
)

var connectorFixtureToken = strings.Repeat("a", 64)

// open composes a connector over in and opens its slot.
func (in *connectorInputs) open(t *testing.T) (*computerConnector, *connectorSlot) {
	t.Helper()
	s := &computerConnector{Connector: in.composed(t), root: in.held}
	if _, err := s.Open(context.Background(), "open", wire.ComputerConnectorOpen{Publication: in.publish, RuntimeId: "runtime",
		ConnectorGeneration: "9007199254740993", LaunchDigest: strings.Repeat("b", 64)}); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = s.Shutdown() })
	return s, connectorSlotHandle(t, s)
}

func TestSlotPortKeepsItsRootAndSlot(t *testing.T) {
	composed, other := connectorComposition(t).composed(t), connectorComposition(t).composed(t)
	first, second := &connectorSlot{}, &connectorSlot{}
	if composed.SlotPort(first) != composed.SlotPort(first) || composed.SlotPort(first) == composed.SlotPort(second) || composed.SlotPort(first) == other.SlotPort(first) {
		t.Fatal("slot identity changed")
	}
	bare := session.PortOf[*container.ConnectorParts](first, nil)
	if (&container.Connector{}).SlotPort(first) != bare || bare == composed.SlotPort(first) {
		t.Fatal("slot identity changed without a composition")
	}
	empty := session.PortOf[*container.ConnectorParts](nil, nil)
	if empty.Routed() || empty.Ready() {
		t.Fatal("no slot reported facts")
	}
	if bare.Routed() || bare.Ready() {
		t.Fatal("a slot without a root is ready")
	}
}

// A connector's ports answer from its own root and the slot's parts.
func TestSlotPortsAnswerFromTheirRootAndParts(t *testing.T) {
	in := connectorComposition(t)
	edits := mutationsvc.Writer{}
	in.edits = func() mutationsvc.Writer { return edits }
	s, slot := in.open(t)
	port, parts := s.SlotPort(slot), slot.Attachment()
	if !port.Routed() || port.Ready() {
		t.Fatal("a composed root without a mutation owner")
	}
	// The writer is read when asked, never at construction.
	for _, tc := range []struct{ records, joined bool }{{false, false}, {false, true}, {true, false}, {true, true}} {
		edits = mutationsvc.Writer{Joined: tc.joined}
		if tc.records {
			edits.Records = &struct{ mutationsvc.Records }{}
		}
		if port.Ready() != (tc.records && tc.joined) {
			t.Fatal("writes", tc)
		}
	}
	original := *parts
	defer func() { *parts = original }()

	foreign, _ := connectorComposition(t).composed(t).Guard(connectordomain.Host{}, connectorwire.Publication{}, 1)
	parts.Guard = foreign.Guard
	if port.Ready() {
		t.Fatal("guard of another root")
	}
	parts.Guard = nil
	if port.Ready() {
		t.Fatal("parts without a guard")
	}
	parts.Guard, parts.Route = original.Guard, nil
	if port.Routed() || port.Ready() {
		t.Fatal("parts without a route")
	}
	parts.Route = &execution.Capability{Sealed: authority.Approval{OwnerID: "owner"}}
	if port.Routed() || port.Ready() || port.Sealed().OwnerID != "owner" {
		t.Fatal("route without an issuer")
	}
	// A refused admission answers no lease, not a typed nil.
	refused := errors.New("refused")
	parts.Route.BeforeAdmission = func(context.Context) error { return refused }
	if lease, err := port.Admit(t.Context(), authority.Read); lease != nil || err != refused {
		t.Fatal("admit", lease, err)
	}
	parts.Route.Clock = accessrepo.Clock{}
	if !port.Routed() {
		t.Fatal("issuer")
	}
	if err := port.Current(t.Context(), nil); err == nil {
		t.Fatal("current without an inspection")
	}
}

func TestGuardAndStartUseTheSlotParts(t *testing.T) {
	in := connectorComposition(t)
	c := in.composed(t)
	dialled := errors.New("dialled")
	var bound wire.ComputerConnectorBinding
	c.Dial = func(_ context.Context, b wire.ComputerConnectorBinding, methods map[string]envelope.Method) (computerclient.ConnectorTransport, error) {
		bound = b
		if len(methods) != 1 {
			t.Fatal("socket methods", methods)
		}
		return nil, dialled
	}
	parts, guard := c.Guard(connectordomain.Host{}, connectorwire.Publication{}, 1)
	if parts.Guard == nil || guard != computercapability.ConnectorRevocation(parts.Guard) || !parts.Guard.Joins(in.root) {
		t.Fatal("guard of another root")
	}
	parts.Methods = map[string]envelope.Method{"one": {}}
	if _, err := c.Start(context.Background(), parts, connectorwire.Binding{RuntimeID: "runtime", ConnectorGeneration: "1"}); err != dialled || bound.RuntimeId != "runtime" {
		t.Fatal("start", err, bound)
	}
}

// The socket of a slot serves writes over a writer with records, and commands
// over the shell selected then.
func TestSlotServesWritesAndCommandsOfTheMoment(t *testing.T) {
	for _, tc := range []struct{ records, shell bool }{{false, false}, {false, true}, {true, false}, {true, true}} {
		in := connectorComposition(t)
		edits := mutationsvc.Writer{}
		if tc.records {
			edits = mutationsvc.Writer{Records: connectorRecords{}, Joined: true}
		}
		in.edits = func() mutationsvc.Writer { return edits }
		if tc.shell {
			in.shell = func() computercapability.ShellSelection { return connectorShell }
		}
		in.open(t)
		_, writes := in.endpoint.methods["computer.workspace.write"]
		_, commands := in.endpoint.methods["computer.process.start"]
		if writes != tc.records || commands != (tc.records && tc.shell) {
			t.Fatal(tc, "writes", writes, "commands", commands)
		}
	}
}
