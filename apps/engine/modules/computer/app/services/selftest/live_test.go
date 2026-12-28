package selftest

import (
	"context"
	"errors"
	"slices"
	"testing"

	"github.com/legrch/farol/apps/engine/modules/computer/app/ports/capability"
	"github.com/legrch/farol/apps/engine/modules/computer/app/ports/client"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/connector"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/selftest"
)

func TestStepsSelectionAndRouteFollowTheSlot(t *testing.T) {
	slot := guardedSlot()
	publication := slot.publication
	service := &Service{}
	c := Connector{Boundary: boundary(), Slot: slot, Scratch: func() Scratch { return Scratch{Service: service} }}
	steps := c.Steps(publication)
	if !steps.Selected() || !steps.Routed() {
		t.Fatal("current slot refused")
	}
	slot.attached = false
	if !steps.Selected() || steps.Routed() {
		t.Fatal("slot without a route")
	}
	slot.guarded = false
	if steps.Selected() {
		t.Fatal("unguarded slot selected")
	}
	slot.guarded, slot.publication = true, connector.Publication{Generation: "4"}
	if steps.Selected() {
		t.Fatal("replaced publication selected")
	}
	slot.present, slot.attached = false, true
	if steps.Selected() || steps.Routed() {
		t.Fatal("absent slot")
	}
	slot.present, slot.publication = true, publication
	service = nil
	if steps.Selected() || steps.Routed() {
		t.Fatal("slot without a ledger owner")
	}
}

// checksDouble records each check it is asked for.
type checksDouble struct{ asked *[]string }

func (c checksDouble) Bound(kind client.SelfTestCheckKind) bool {
	*c.asked = append(*c.asked, "bound "+string(kind))
	return true
}
func (c checksDouble) Check(_ context.Context, r client.SelfTestCheckInput) (*client.SelfTestCheck, error) {
	*c.asked = append(*c.asked, "check "+string(r.Kind))
	return &client.SelfTestCheck{}, nil
}

// filesDouble refuses every call with err.
type filesDouble struct {
	capability.SelfTestFiles
	err error
}

func (f filesDouble) Observe(context.Context, string, string, string) (*selftest.Outcome, error) {
	return nil, f.err
}

// Every effect's error is classified through the boundary, and each check is
// made over the slot's checks as they are then.
func TestStepsClassifyAndCheckThroughTheSlot(t *testing.T) {
	slot := guardedSlot()
	cause := errors.New("cause")
	classified := errors.New("classified")
	var errs []error
	var asked []string
	read := 0
	c := Connector{Boundary: boundary(), Slot: slot,
		Confirm: func(context.Context, connector.Execution) error { return cause },
		Files:   filesDouble{err: cause},
		Checks: func() capability.SelfTestChecks {
			read++
			return checksDouble{&asked}
		}}
	c.Failure = func(err error) error { errs = append(errs, err); return classified }
	steps := c.Steps(slot.publication)
	if steps.Confirm(context.Background()) != classified || steps.Unavailable() != classified {
		t.Fatal("unclassified")
	}
	if len(errs) != 2 || errs[0] != cause || !unavailableFailure(errs[1]) {
		t.Fatal(errs)
	}
	errs = nil
	effects := []func() error{
		func() error {
			_, err := steps.CreateScratch(context.Background(), nil, "op", "work")
			return err
		},
		func() error { _, err := steps.Mutate(context.Background(), nil, "op", "call", false); return err },
		func() error { _, err := steps.Observe(context.Background(), "op", "work", "path"); return err },
		func() error { _, err := steps.Cleanup(context.Background(), nil); return err },
	}
	for i, effect := range effects {
		if effect() != classified || len(errs) != i+1 {
			t.Fatal("effect", i, errs)
		}
	}
	if !invalidFailure(errs[0]) || !invalidFailure(errs[1]) || errs[2] != cause || !unavailableFailure(errs[3]) {
		t.Fatal(errs)
	}
	if read != 0 || !steps.Bound(client.SelfTestRead) || read != 1 {
		t.Fatal("bound", read)
	}
	if _, err := steps.Check(context.Background(), client.SelfTestCheckInput{Kind: client.SelfTestCatalogue}); err != nil || read != 2 || !slices.Equal(asked, []string{"bound read", "check catalogue"}) {
		t.Fatal(err, read, asked)
	}
}
