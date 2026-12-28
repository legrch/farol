package connector

import (
	"context"
	"errors"
	"testing"

	"github.com/legrch/farol/apps/engine/modules/computer/app/ports/capability"
	"github.com/legrch/farol/apps/engine/modules/computer/app/ports/client"
	"github.com/legrch/farol/apps/engine/modules/computer/app/ports/store"
	"github.com/legrch/farol/apps/engine/modules/computer/app/services/execution"
	mutationsvc "github.com/legrch/farol/apps/engine/modules/computer/app/services/mutation"
	processsvc "github.com/legrch/farol/apps/engine/modules/computer/app/services/process"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/authority"
	domain "github.com/legrch/farol/apps/engine/modules/computer/domain/connector"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/process"
	wire "github.com/legrch/farol/gen/desktop/v1"
	"github.com/legrch/farol/pkg/envelope"
)

var errRouteDial = errors.New("dialled")

func routeDial(context.Context, wire.ComputerConnectorBinding, map[string]envelope.Method) (client.ConnectorTransport, error) {
	return nil, errRouteDial
}

// A connector's ports answer from its own root and the slot's parts.
func TestSlotPortsAnswerFromTheirRootAndParts(t *testing.T) {
	composed, err := Compose(context.Background(), connectorDependencies(t))
	if err != nil {
		t.Fatal(err)
	}
	other, err := Compose(context.Background(), connectorDependencies(t))
	if err != nil {
		t.Fatal(err)
	}
	first, second := &Slot{}, &Slot{}
	if composed.SlotPort(first) != composed.SlotPort(first) || composed.SlotPort(first) == composed.SlotPort(second) || composed.SlotPort(first) == other.SlotPort(first) {
		t.Fatal("slot identity changed")
	}
	var missing *Connector
	if missing.SlotPort(first) != missing.SlotPort(first) || missing.SlotPort(first) == composed.SlotPort(first) {
		t.Fatal("slot identity changed without a connector")
	}
	empty := missing.SlotPort(nil)
	if empty.Present() || empty.Guarded() || empty.Attached() || empty.Routed() || empty.Ready() {
		t.Fatal("no slot reported facts")
	}
	if rootless.Composed() {
		t.Fatal("composed without a root")
	}

	home := composed.home
	if !home.Composed() || home.Writes() {
		t.Fatal("a composed root without a mutation owner")
	}
	// The writer is read when asked, never at construction.
	for _, tc := range []struct{ records, joined bool }{{false, false}, {false, true}, {true, false}, {true, true}} {
		composed.Writer = func() Writer {
			w := Writer{Edits: mutationsvc.Writer{Joined: tc.joined}}
			if tc.records {
				w.Edits.Records = &struct{ mutationsvc.Records }{}
			}
			return w
		}
		if home.Writes() != (tc.records && tc.joined) {
			t.Fatal("writes", tc)
		}
	}

	parts := &Parts{}
	if home.Guarded(parts) || home.Routed(parts) {
		t.Fatal("parts before the open wrote them")
	}
	parts, _ = composed.Guard(domain.Host{}, domain.Publication{}, 1)
	if !home.Guarded(parts) || !home.Joins(parts) || other.home.Joins(parts) {
		t.Fatal("guard of another root")
	}
	parts.Route = &execution.Route{Sealed: authority.Approval{OwnerID: "owner"}}
	if !home.Routed(parts) || home.Issues(parts) || home.Sealed(parts).OwnerID != "owner" {
		t.Fatal("route without an issuer")
	}
	// A refused admission answers no lease, not a typed nil.
	parts.Route.BeforeAdmission = func(context.Context) error { return errRouteDial }
	if lease, err := home.Admit(t.Context(), parts, authority.Read); lease != nil || err != errRouteDial {
		t.Fatal("admit", lease, err)
	}
	parts.Route.Issuer = &execution.Service{}
	if !home.Issues(parts) {
		t.Fatal("issuer")
	}
	if err := home.Current(t.Context(), parts, domain.Host{}, nil); err == nil {
		t.Fatal("current without an inspection")
	}
}

func TestGuardAndStartUseTheSlotParts(t *testing.T) {
	d := connectorDependencies(t)
	var bound wire.ComputerConnectorBinding
	d.Dial = func(_ context.Context, b wire.ComputerConnectorBinding, methods map[string]envelope.Method) (client.ConnectorTransport, error) {
		bound = b
		if len(methods) != 1 {
			t.Fatal("socket methods", methods)
		}
		return nil, errRouteDial
	}
	c, err := Compose(context.Background(), d)
	if err != nil {
		t.Fatal(err)
	}
	parts, guard := c.Guard(domain.Host{}, domain.Publication{}, 1)
	if parts.Guard == nil || guard != capability.ConnectorRevocation(parts.Guard) || !parts.Guard.Joins(c.Dependencies.Publications) {
		t.Fatal("guard of another root")
	}
	parts.Methods = map[string]envelope.Method{"one": {}}
	if _, err := c.Start(context.Background(), parts, domain.Binding{RuntimeID: "runtime", ConnectorGeneration: "1"}); err != errRouteDial || bound.RuntimeId != "runtime" {
		t.Fatal("start", err, bound)
	}
}

type attachedSlot struct{ parts *Parts }

func (s attachedSlot) Attachment() *Parts { return s.parts }

func TestSlotRouteReadsTheSlotsRouteOfTheMoment(t *testing.T) {
	native := &struct{ store.Workspace }{}
	scratch := &struct{ store.ScratchReader }{}
	parts := &Parts{Route: &execution.Route{Workspace: native}, Scratch: scratch}
	over, fixture, selected := SlotRoute(attachedSlot{parts})
	if over != store.Workspace(native) || fixture != store.ScratchReader(scratch) || selected() != parts.Route {
		t.Fatal("route", over)
	}
	parts.Route = &execution.Route{}
	if selected() != parts.Route {
		t.Fatal("a stale route")
	}
}

// The writes of a slot are composition's, over this connector and that slot.
func TestSlotWritesAreThoseOfTheSlot(t *testing.T) {
	c, slot := &Connector{}, &Slot{}
	if methods, err := c.mutationMethods(slot); methods != nil || err != nil {
		t.Fatal("writes without a composition", err)
	}
	var served capability.Slot
	c.Mutations = func(_ func() *mutationsvc.Connector, over capability.Slot, check func(context.Context, domain.Execution) error) (map[string]envelope.Method, error) {
		served = over
		return map[string]envelope.Method{"one": {}}, errRouteDial
	}
	if methods, err := c.mutationMethods(slot); len(methods) != 1 || err != errRouteDial || served != capability.Slot(c.SlotPort(slot)) {
		t.Fatal(methods, err)
	}
}

// The commands of a slot are composition's, over the selected shell.
func TestSlotCommandsAreThoseOfTheSlot(t *testing.T) {
	c, slot := &Connector{}, &Slot{}
	if methods, err := c.processMethods(slot, nil); methods != nil || err != nil {
		t.Fatal("commands without a composition", err)
	}
	var served capability.Slot
	var selected capability.ShellSelection
	c.Processes = func(_ func() *processsvc.Connector, over capability.Slot, _ func(context.Context, domain.Execution) error, shell capability.ShellSelection) (map[string]envelope.Method, error) {
		served, selected = over, shell
		return map[string]envelope.Method{"one": {}}, errRouteDial
	}
	shell := func(context.Context, capability.Execution, process.ShellInput) (client.Prepared, client.ObservationWorkspace, error) {
		return nil, nil, nil
	}
	if methods, err := c.processMethods(slot, shell); len(methods) != 1 || err != errRouteDial || served != capability.Slot(c.SlotPort(slot)) || selected == nil {
		t.Fatal(methods, err)
	}
}
