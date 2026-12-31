package root

import (
	"context"
	"errors"
	"testing"

	"github.com/legrch/farol/apps/engine/modules/computer/app/capabilities/execution"
	"github.com/legrch/farol/apps/engine/modules/computer/app/capabilities/session"
	writecap "github.com/legrch/farol/apps/engine/modules/computer/app/capabilities/write"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/authority"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/connector"
	connectorwire "github.com/legrch/farol/apps/engine/modules/computer/domain/connector/wire"
)

func TestSlotPortKeepsItsRootAndSlot(t *testing.T) {
	c, other := New(newFixture(t).dependencies()), New(newFixture(t).dependencies())
	first, second := &session.Slot[*Parts[methods]]{}, &session.Slot[*Parts[methods]]{}
	if c.SlotPort(first) != c.SlotPort(first) || c.SlotPort(first) == c.SlotPort(second) || c.SlotPort(first) == other.SlotPort(first) {
		t.Fatal("slot identity changed")
	}
	var none *Capability[methods]
	bare := session.PortOf[*Parts[methods]](first, nil)
	if none.SlotPort(first) != bare || bare == c.SlotPort(first) || bare.Routed() || bare.Ready() {
		t.Fatal("a slot without a root")
	}
}

// The ports of a slot answer from the root and the parts as they are when asked.
func TestSlotPortAnswersFromItsRootAndParts(t *testing.T) {
	f := newFixture(t)
	c := New(f.dependencies())
	// A slot of no Open holds no parts: the test gives them to the home of one.
	parts := &Parts[methods]{}
	home := c.home
	if !home.Composed() || home.Guarded(parts) || home.Routed(parts) {
		t.Fatal("empty parts")
	}
	for _, tc := range []struct{ records, joined bool }{{false, false}, {false, true}, {true, false}, {true, true}} {
		f.writer = writecap.Writer{Joined: tc.joined}
		if tc.records {
			f.writer.Records = &struct{ writecap.Records }{}
		}
		if home.Writes() != (tc.records && tc.joined) {
			t.Fatal("writes", tc)
		}
	}
	foreign, _ := New(newFixture(t).dependencies()).Guard(connector.Host{}, connectorwire.Publication{}, 1)
	own, _ := c.Guard(connector.Host{}, connectorwire.Publication{}, 1)
	parts.Guard = foreign.Guard
	if !home.Guarded(parts) || home.Joins(parts) {
		t.Fatal("guard of another root")
	}
	parts.Guard = own.Guard
	if !home.Joins(parts) {
		t.Fatal("guard of this root")
	}
	refused := errors.New("refused")
	parts.Route = &execution.Capability{Sealed: authority.Approval{OwnerID: "owner"}, BeforeAdmission: func(context.Context) error { return refused }}
	if !home.Routed(parts) || home.Issues(parts) || home.Sealed(parts).OwnerID != "owner" {
		t.Fatal("route without an issuer")
	}
	parts.Route.Clock = clock{}
	if !home.Issues(parts) {
		t.Fatal("issuer")
	}
	// A refused admission answers no lease, not a typed nil.
	if lease, err := home.Admit(context.Background(), parts, authority.Read); lease != nil || err != refused {
		t.Fatal("admit", lease, err)
	}
}
