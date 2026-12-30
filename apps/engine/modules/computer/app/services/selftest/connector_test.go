package selftest

import (
	"context"
	"errors"
	"slices"
	"sync"
	"testing"

	"github.com/legrch/farol/apps/engine/modules/computer/app/ports/capability"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/authority"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/connector"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/connector/wire"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/mutation"
)

// slotFake is one connector slot with settable presence facts.
type slotFake struct {
	present, guarded, attached bool
	publication                wire.Publication
	execution                  wire.Execution
}

func (s *slotFake) Present() bool                 { return s.present }
func (s *slotFake) Guarded() bool                 { return s.guarded }
func (s *slotFake) Attached() bool                { return s.attached }
func (s *slotFake) Publication() wire.Publication { return s.publication }
func (s *slotFake) Execution() wire.Execution     { return s.execution }
func (s *slotFake) Binding() wire.Binding         { return wire.Binding{} }
func (s *slotFake) Host() connector.Host          { return connector.Host{} }
func (s *slotFake) Commands() authority.Commands  { return authority.NoCommands }
func (s *slotFake) Sealed() authority.Approval    { return authority.Approval{} }
func (s *slotFake) Routed() bool                  { return s.attached }
func (s *slotFake) Ready() bool                   { return s.present }
func (s *slotFake) Admit(context.Context, authority.Capability) (capability.Execution, error) {
	return nil, nil
}
func (s *slotFake) Current(context.Context, func(bool) error) error { return nil }

func guardedSlot() *slotFake {
	return &slotFake{present: true, guarded: true, attached: true, publication: wire.Publication{Generation: "3"}, execution: wire.Execution{TaskEpoch: "7"}}
}

func invalidFailure(err error) bool     { return err == errInvalid }
func unavailableFailure(err error) bool { return err == errStore }

// boundary is what composition gives every self-test, with failures of its own.
func boundary() Boundary {
	return Boundary{Valid: func(id string) bool { return id != "" }, Gate: func() Gate { return &sync.Mutex{} }, Invalid: invalid, Unavailable: storeUnavailable,
		Failure: func(err error) error { return err }}
}

func TestZeroConnectorRefusesEveryOperation(t *testing.T) {
	slot := guardedSlot()
	publication := slot.publication
	ctx := context.Background()
	for _, c := range []Connector{{Boundary: boundary()}, {Boundary: boundary(), Slot: slot}} {
		if out, err := c.Open(ctx, "work", "op", publication); out != nil || !unavailableFailure(err) {
			t.Fatal("open", out, err)
		}
		if out, err := c.Select(ctx, "work", "op", publication); out != nil || !unavailableFailure(err) {
			t.Fatal("select", out, err)
		}
		if out, err := c.Markers(ctx, "work"); out != nil || !invalidFailure(err) {
			t.Fatal("markers", out, err)
		}
		if out, err := c.History(ctx, "work"); out != nil || !invalidFailure(err) {
			t.Fatal("history", out, err)
		}
		if out, err := c.Observe(ctx, mutation.SelfTestBinding{}); out.Status != "unknown" || !invalidFailure(err) {
			t.Fatal("observe", out, err)
		}
		if c.Operations().MarkerRepository() != nil {
			t.Fatal("marker repository without an owner")
		}
		if c.Operations().Owner() != (Owner{}) {
			t.Fatal("identity without a root")
		}
	}
}

// Reserved judges the slot before the owner: a slot that is absent,
// unguarded or under another publication is a bad request, and only then is a
// missing owner unavailable.
func TestReservedJudgesTheSlotBeforeTheOwner(t *testing.T) {
	publication := guardedSlot().publication
	for name, slot := range map[string]*slotFake{
		"absent":    {publication: publication, guarded: true},
		"unguarded": {publication: publication, present: true},
		"replaced":  {publication: wire.Publication{Generation: "4"}, present: true, guarded: true},
	} {
		if out, err := (Connector{Boundary: boundary(), Slot: slot}).Reserved("work", "op", publication); out != nil || !invalidFailure(err) {
			t.Fatal(name, out, err)
		}
	}
	if out, err := (Connector{Boundary: boundary(), Slot: guardedSlot()}).Reserved("work", "op", publication); out != nil || !unavailableFailure(err) {
		t.Fatal("owner", out, err)
	}
}

func TestOpeningIsReadyOnlyOnTheExactJoinedSlot(t *testing.T) {
	slot := guardedSlot()
	publication := slot.publication
	var confirmed []wire.Execution
	var authorized []wire.Publication
	joined := true
	c := Connector{Boundary: boundary(), Slot: slot, Joined: func() bool { return joined },
		Identity: func() Owner { return Owner{OwnerID: "owner"} },
		Confirm: func(_ context.Context, e wire.Execution) error {
			confirmed = append(confirmed, e)
			return nil
		},
		Authority: func(_ context.Context, p wire.Publication) error {
			authorized = append(authorized, p)
			return nil
		}}
	open := c.opening(Scratch{}, "work", "op", publication)
	if !open.ready || open.operation != "op" || open.workspace != "work" || open.generation != "3" || open.owner.OwnerID != "owner" || open.repository != nil {
		t.Fatalf("%+v", open)
	}
	if open.confirm(context.Background()) != nil || open.authority(context.Background()) != nil {
		t.Fatal("checks refused")
	}
	if len(confirmed) != 1 || confirmed[0] != slot.execution || len(authorized) != 1 || authorized[0] != publication {
		t.Fatal(confirmed, authorized)
	}
	if open.origin != c.opening(Scratch{}, "work", "op", publication).origin {
		t.Fatal("same slot and publication are one origin")
	}
	for name, change := range map[string]func(){
		"not joined": func() { joined = false },
		"unguarded":  func() { joined, slot.guarded = true, false },
		"absent":     func() { slot.guarded, slot.present = true, false },
		"replaced":   func() { slot.present, slot.publication = true, wire.Publication{Generation: "4"} },
	} {
		slot.present, slot.guarded, slot.publication, joined = true, true, publication, true
		change()
		if c.opening(Scratch{}, "work", "op", publication).ready {
			t.Fatal(name)
		}
	}
}

// A composition that forgot the boundary refuses, never panics.
func TestConnectorWithoutItsBoundaryRefuses(t *testing.T) {
	if out, err := (Connector{}).Open(context.Background(), "work", "op", wire.Publication{}); out != nil || err != ErrUnavailable {
		t.Fatal("open", out, err)
	}
	if out, err := (Connector{}).Markers(context.Background(), "work"); out != nil || err != ErrUnavailable {
		t.Fatal("markers", out, err)
	}
}

// One missing part of the boundary is no boundary: nothing of the root is read.
func TestConnectorWithAPartOfItsBoundaryHasNoOwner(t *testing.T) {
	whole := boundary()
	for name, breaks := range map[string]func(*Boundary){
		"valid":       func(b *Boundary) { b.Valid = nil },
		"gate":        func(b *Boundary) { b.Gate = nil },
		"invalid":     func(b *Boundary) { b.Invalid = nil },
		"unavailable": func(b *Boundary) { b.Unavailable = nil },
		"failure":     func(b *Boundary) { b.Failure = nil },
	} {
		part, reads := whole, 0
		breaks(&part)
		slot := guardedSlot()
		c := Connector{Boundary: part, Slot: slot, Joined: func() bool { return true },
			Scratch: func() Scratch { reads++; return Scratch{Service: &Service{}} }}
		steps := c.Steps(slot.publication)
		_, open := c.Open(context.Background(), "work", "op", slot.publication)
		_, created := c.CreateScratch(context.Background(), nil, "op", "work", slot.publication)
		_, cleaned := c.CleanupScratch(context.Background(), nil, slot.publication)
		_, markers := c.Markers(context.Background(), "work")
		if reads != 0 || steps.Selected() || steps.Routed() || open == nil || created == nil || cleaned == nil || markers == nil || steps.Unavailable() == nil {
			t.Fatal(name, reads, open, created, cleaned, markers)
		}
	}
}

func TestSelectionTakesTheCurrentSlotOncePerCall(t *testing.T) {
	var calls []string
	refusal, held := errors.New("no slot"), guardedSlot()
	selection := Selection(func(context.Context) (*slotFake, error) {
		calls = append(calls, "slot")
		return held, refusal
	}, func(s *slotFake) Connector {
		if s != held {
			t.Fatal("another slot", s)
		}
		calls = append(calls, "over")
		return Connector{Boundary: boundary(), Slot: s}
	})
	if len(calls) != 0 {
		t.Fatal("selected before it was asked", calls)
	}
	if slot, err := selection(context.Background()); slot != nil || err != refusal || !slices.Equal(calls, []string{"slot"}) {
		t.Fatal("refused selection", slot, err, calls)
	}
	refusal, calls = nil, nil
	if slot, err := selection(context.Background()); slot == nil || err != nil || slot.Select == nil || !slices.Equal(calls, []string{"slot", "over"}) {
		t.Fatal("selection", slot, err, calls)
	}
}

func TestIdentityOfReadsTheRootWhenCalled(t *testing.T) {
	owner := "early"
	identity := IdentityOf(func() authority.PublicationIdentity {
		return authority.PublicationIdentity{ProfileID: "profile", BackendGeneration: "backend", OwnerID: owner, ComputerID: "computer"}
	})
	owner = "owner"
	if got := identity(); got != (Owner{OwnerID: "owner", ProfileID: "profile", ComputerID: "computer"}) {
		t.Fatal(got)
	}
}

func (*slotFake) ConnectionID() string { return "chatgpt" }
