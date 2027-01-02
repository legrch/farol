package root

import (
	"context"
	"errors"
	"testing"

	executioncap "github.com/legrch/farol/apps/engine/modules/computer/app/capabilities/execution"
	sessioncap "github.com/legrch/farol/apps/engine/modules/computer/app/capabilities/session"
	writecap "github.com/legrch/farol/apps/engine/modules/computer/app/capabilities/write"
	capabilityport "github.com/legrch/farol/apps/engine/modules/computer/app/ports/capability"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/authority"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/connector"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/identity"
)

func TestSlotPortKeepsItsRootAndSlot(t *testing.T) {
	c, other := New(newFixture(t).dependencies()), New(newFixture(t).dependencies())
	first, second := &sessioncap.Slot[*Parts[methods]]{}, &sessioncap.Slot[*Parts[methods]]{}
	if c.SlotPort(first) != c.SlotPort(first) || c.SlotPort(first) == c.SlotPort(second) || c.SlotPort(first) == other.SlotPort(first) {
		t.Fatal("slot identity changed")
	}
	var none *Capability[methods]
	bare := sessioncap.PortOf[*Parts[methods]](first, nil)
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
	for _, tc := range []struct {
		records bool
		joined  bool
	}{{false, false}, {false, true}, {true, false}, {true, true}} {
		f.writer = writecap.Writer{Joined: tc.joined}
		if tc.records {
			f.writer.Records = &struct {
				writecap.Records
			}{}
		}
		if home.Writes() != (tc.records && tc.joined) {
			t.Fatal("writes", tc)
		}
	}
	foreign := New(newFixture(t).dependencies()).Guard(capabilityport.GuardParams{
		Host:        connector.Host{},
		Publication: identity.Publication{},
		Fence:       1,
	}).Attachment
	own := c.Guard(capabilityport.GuardParams{
		Host:        connector.Host{},
		Publication: identity.Publication{},
		Fence:       1,
	}).Attachment
	parts.Guard = foreign.Guard
	if !home.Guarded(parts) || home.Joins(parts) {
		t.Fatal("guard of another root")
	}
	parts.Guard = own.Guard
	if !home.Joins(parts) {
		t.Fatal("guard of this root")
	}
	refused := errors.New("refused")
	parts.Route = &executioncap.Capability{
		Sealed:  authority.Approval{OwnerID: "owner"},
		Renewal: admissionDouble(func(context.Context) error { return refused }),
	}
	if !home.Routed(parts) || home.Issues(parts) || home.Sealed(parts).OwnerID != "owner" {
		t.Fatal("route without an issuer")
	}
	parts.Route.Clock = testClock{}
	if !home.Issues(parts) {
		t.Fatal("issuer")
	}
	// A refused admission answers no lease, not a typed nil.
	if lease, err := home.Admit(context.Background(), capabilityport.AdmitParams[*Parts[methods]]{
		Attachment: parts,
		Kind:       authority.Read,
	}); lease != nil || err != refused {
		t.Fatal("admit", lease, err)
	}
}
