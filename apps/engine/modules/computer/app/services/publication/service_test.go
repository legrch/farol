package publication

import (
	"context"
	"errors"
	"reflect"
	"testing"

	"github.com/legrch/farol/apps/engine/modules/computer/domain/connector"
)

func TestNewRequiresEveryPort(t *testing.T) {
	h := &harness{}
	full := h.dependencies()
	for name, edit := range map[string]func(*Dependencies){
		"effects":     func(d *Dependencies) { d.Effects = nil },
		"projection":  func(d *Dependencies) { d.Projection = nil },
		"fence":       func(d *Dependencies) { d.Fence = nil },
		"state":       func(d *Dependencies) { d.State = nil },
		"claims":      func(d *Dependencies) { d.Claims = nil },
		"store":       func(d *Dependencies) { d.Store = nil },
		"codec":       func(d *Dependencies) { d.Codec = nil },
		"identity":    func(d *Dependencies) { d.Identity = nil },
		"clock":       func(d *Dependencies) { d.Clock = nil },
		"timers":      func(d *Dependencies) { d.Timers = nil },
		"ids":         func(d *Dependencies) { d.NewID = nil },
		"unavailable": func(d *Dependencies) { d.Unavailable = nil },
		"unknown":     func(d *Dependencies) { d.PublicationUnknown = nil },
	} {
		d := full
		edit(&d)
		if s, err := New(d); !errors.Is(err, ErrDependencies) || s != nil {
			t.Fatal(name, err)
		}
	}
	d := full
	d.Claims = func(Gate, func() bool) (Claims, error) { return nil, nil }
	if s, err := New(d); !errors.Is(err, ErrDependencies) || s != nil {
		t.Fatal("nil claim set", err)
	}
	failed := errors.New("claims")
	d.Claims = func(Gate, func() bool) (Claims, error) { return nil, failed }
	if s, err := New(d); !errors.Is(err, failed) || s != nil {
		t.Fatal("claim set failure", err)
	}
}

// The claim set is built over the State gate itself and reads the
// revocation with it held, so a poison and a claim are one decision.
func TestNewBuildsTheClaimSetOverTheStateGate(t *testing.T) {
	h := &harness{}
	var gate Gate
	d := h.dependencies()
	inner := d.Claims
	d.Claims = func(state Gate, revoked func() bool) (Claims, error) {
		gate = state
		return inner(state, revoked)
	}
	svc, err := New(d)
	if err != nil {
		t.Fatal(err)
	}
	h.svc = svc
	if gate != Gate(&h.state) {
		t.Fatal("claim set gate is not the State gate")
	}
	if err := svc.claims.Claim("op"); err != nil || len(h.stateHeld) != 1 || !h.stateHeld[0] {
		t.Fatal("claim", err, h.stateHeld)
	}
	if _, err := svc.Poison(context.Background(), PoisonCommand{}); err != nil {
		t.Fatal(err)
	}
	if err := svc.claims.Claim("after"); !errors.Is(err, errUnavailable) || len(h.claimed) != 1 {
		t.Fatal("unknown root claimed", err, h.claimed)
	}
}

// Held reads only the fields of the gates the caller names, and takes none.
func TestHeldReadsOnlyTheNamedGates(t *testing.T) {
	h := newHarness(t)
	h.effects.Lock()
	h.fence.Lock()
	h.state.Lock()
	h.svc.revision, h.svc.active, h.svc.exhausted, h.svc.unknown, h.svc.retiring = 4, true, true, true, true
	h.svc.known = &Known{Publication: connector.Publication{Fence: "4"}, RefreshCount: 2}
	held := func(q HeldQuery) HeldResult {
		out, err := h.svc.Held(context.Background(), q)
		if err != nil {
			t.Fatal(err)
		}
		return *out
	}
	all := held(HeldQuery{Fence: true, State: true, Effects: true, Known: true})
	fence, state, effects := held(HeldQuery{Fence: true, Known: true}), held(HeldQuery{State: true, Known: true}), held(HeldQuery{Effects: true, Known: true})
	bit, none := held(HeldQuery{State: true}), held(HeldQuery{})
	h.state.Unlock()
	h.fence.Unlock()
	h.effects.Unlock()
	if all.Known == nil || state.Known == nil || all.Known == h.svc.known || state.Known == h.svc.known ||
		!reflect.DeepEqual(*all.Known, *h.svc.known) || !reflect.DeepEqual(*state.Known, *h.svc.known) {
		t.Fatal("record not copied under State", all.Known, state.Known)
	}
	all.Known, state.Known = nil, nil
	if all != (HeldResult{Revision: 4, Active: true, Exhausted: true, Unknown: true, Retiring: true}) ||
		fence != (HeldResult{Revision: 4, Active: true, Exhausted: true}) || state != (HeldResult{Unknown: true}) ||
		effects != (HeldResult{Retiring: true}) || bit != (HeldResult{Unknown: true}) || none != (HeldResult{}) {
		t.Fatal(all, fence, state, effects, bit, none)
	}
}

// The selection is read through a record that may not exist.
func TestCarriedIsTheRecordsSelection(t *testing.T) {
	var absent *Known
	task := &struct{ name string }{"task"}
	if absent.Carried() != nil || (&Known{}).Carried() != nil || (&Known{Task: task}).Carried() != any(task) {
		t.Fatal("selection crossed", absent.Carried())
	}
}
