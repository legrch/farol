package connector

import (
	"context"
	"errors"
	"testing"

	"github.com/legrch/farol/apps/engine/modules/computer/app/ports/capability"
	"github.com/legrch/farol/apps/engine/modules/computer/app/ports/client"
	"github.com/legrch/farol/apps/engine/modules/computer/app/ports/repo"
	"github.com/legrch/farol/apps/engine/modules/computer/app/ports/store"
	mutationsvc "github.com/legrch/farol/apps/engine/modules/computer/app/services/mutation"
	processsvc "github.com/legrch/farol/apps/engine/modules/computer/app/services/process"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/authority"
	domain "github.com/legrch/farol/apps/engine/modules/computer/domain/connector"
	wire "github.com/legrch/farol/gen/desktop/v1"
	"github.com/legrch/farol/pkg/envelope"
)

var errRouteDial = errors.New("dialled")

func routeDial(context.Context, wire.ComputerConnectorBinding, map[string]envelope.Method) (client.ConnectorTransport, error) {
	return nil, errRouteDial
}

// A slot port is equal to another exactly when it is the same incarnation of
// the same connector.
func TestSlotPortKeepsSlotIdentity(t *testing.T) {
	c, first, second := &Connector{}, &Slot{}, &Slot{}
	if c.SlotPort(first) != c.SlotPort(first) || c.SlotPort(first) == c.SlotPort(second) || c.SlotPort(first) == (&Connector{}).SlotPort(first) {
		t.Fatal("slot identity changed")
	}
	var missing *Connector
	empty := missing.SlotPort(nil)
	if empty.Present() || empty.Guarded() || empty.Attached() || empty.Routed() || empty.Ready() {
		t.Fatal("no slot reported facts")
	}
	bare := missing.SlotPort(&Slot{})
	if !bare.Present() || bare.Routed() || bare.Ready() {
		t.Fatal("a slot without a root is ready")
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
	c, err := New(context.Background(), d)
	if err != nil {
		t.Fatal(err)
	}
	parts, guard := c.Guard(repo.ConnectorHost{}, domain.Publication{}, 1)
	if parts.Guard == nil || guard != capability.ConnectorRevocation(parts.Guard) || !parts.Guard.Joins(c.Dependencies.Publications) {
		t.Fatal("guard of another root")
	}
	parts.Methods = map[string]envelope.Method{"one": {}}
	if _, err := c.Start(context.Background(), parts, domain.Binding{RuntimeID: "runtime", ConnectorGeneration: "1"}); err != errRouteDial || bound.RuntimeId != "runtime" {
		t.Fatal("start", err, bound)
	}
}

// A slot lends another module its gate and one lease per call: without a live
// owner the gate runs nothing, and a refused admission lends no lease.
func TestPartsLendTheirGateAndLeaseOnlyWhenLive(t *testing.T) {
	ran := false
	if err := (&Parts{}).WithPublication(context.Background(), func(bool) error { ran = true; return nil }); err == nil || ran {
		t.Fatal("a slot without an owner ran under its gate", err)
	}
	refusal := errors.New("refresh refused")
	parts := &Parts{Route: &Route{BeforeAdmission: func(context.Context) error { return refusal }}}
	if deadline, current, err := parts.ReadLease(context.Background()); err != refusal || current != nil || !deadline.IsZero() {
		t.Fatal("refused admission lent a lease", deadline, err)
	}
	if deadline, current, err := parts.Lease(context.Background(), authority.Write); err != refusal || current != nil || !deadline.IsZero() {
		t.Fatal("refused admission lent a write lease", deadline, err)
	}
	if err := (&Parts{}).Published(context.Background()); err == nil {
		t.Fatal("a slot without an owner is published")
	}
}

type attachedSlot struct{ parts *Parts }

func (s attachedSlot) Attachment() *Parts { return s.parts }

func TestSlotRouteReadsTheSlotsRouteOfTheMoment(t *testing.T) {
	native := &routeWorkspace{}
	parts := &Parts{Route: &Route{Workspace: native}}
	over, selected := SlotRoute(attachedSlot{parts})
	if over != store.Workspace(native) || selected() != parts.Route {
		t.Fatal("route", over)
	}
	parts.Route = &Route{}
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
	shell := func(context.Context, capability.Execution, client.ShellInput) (client.Prepared, client.ObservationWorkspace, error) {
		return nil, nil, nil
	}
	if methods, err := c.processMethods(slot, shell); len(methods) != 1 || err != errRouteDial || served != capability.Slot(c.SlotPort(slot)) || selected == nil {
		t.Fatal(methods, err)
	}
}
