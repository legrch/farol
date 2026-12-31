package mutation

import (
	"context"
	"errors"
	"testing"

	state "github.com/legrch/farol/apps/engine/modules/computer/domain/mutation"
)

func TestObservationNeedsARoutedSlot(t *testing.T) {
	h := newMutationHarness(t)
	h.slot.ready = false
	if _, err := For(h.c, h.slot).observation(context.Background()); err == nil {
		t.Fatal("unrouted slot admitted a read")
	}
	unavailable := errors.New("unavailable")
	h.d.Unavailable = func() error { return unavailable }
	if _, err := For(NewConnector(h.d), h.slot).observation(context.Background()); err != unavailable {
		t.Fatal("composition's refusal was not used", err)
	}
}

func TestObservationRefusesAForeignIdentity(t *testing.T) {
	h := newMutationHarness(t)
	out, err := For(h.c, h.slot).observation(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	id := state.Identity{Scope: state.ScopeConnector, OperationID: "op", OwnerID: "owner", ProfileID: "profile", ComputerID: "computer"}
	called := false
	inspect := func() error { called = true; return nil }
	for _, change := range []func(*state.Identity){
		func(v *state.Identity) { v.OwnerID = "other" },
		func(v *state.Identity) { v.ProfileID = "other" },
		func(v *state.Identity) { v.ComputerID = "other" },
		func(v *state.Identity) { v.Scope = state.ScopeOwnerSettings },
	} {
		foreign := id
		change(&foreign)
		requireCode(t, out.WithMutationObservation(context.Background(), foreign, "work", "note.md", inspect), "COMPUTER_INVALID_REQUEST")
	}
	requireCode(t, out.WithMutationObservation(context.Background(), id, "work", "../x", inspect), "COMPUTER_INVALID_REQUEST")
	if called {
		t.Fatal("refused observation inspected")
	}
}
