package selftest

import (
	"context"
	"errors"
	"slices"
	"testing"

	"github.com/legrch/farol/apps/engine/modules/computer/app/ports/client"
	"github.com/legrch/farol/apps/engine/modules/computer/app/ports/peer"
	"github.com/legrch/farol/apps/engine/modules/computer/app/ports/store"
	selftestsvc "github.com/legrch/farol/apps/engine/modules/computer/app/services/selftest"
	workspacect "github.com/legrch/farol/apps/engine/modules/computer/contracts/workspace"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/authority"
	domain "github.com/legrch/farol/apps/engine/modules/computer/domain/connector"
)

func TestStepsSelectionAndRouteFollowTheSlot(t *testing.T) {
	slot := guardedSlot()
	publication := slot.publication
	service := &selftestsvc.Service{}
	c := Connector{Slot: slot, Owner: func() Owner { return Owner{Service: service} }}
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
	slot.guarded, slot.publication = true, domain.Publication{Generation: "4"}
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

type checkerFake struct{ workspace Workspace }

func (c checkerFake) Bound(client.SelfTestCheckKind) bool { return true }
func (c checkerFake) Check(ctx context.Context, _ client.SelfTestCheckInput) (*client.SelfTestCheck, error) {
	for _, catalogue := range []bool{false, true} {
		if _, err := c.workspace.Select(ctx, nil, peer.TaskBinding{}, authority.Read, catalogue); err != nil {
			return nil, err
		}
	}
	return &client.SelfTestCheck{}, nil
}

// Every effect's error is classified through the bridge, and a check selects
// the catalogue's contract only when it asks for the catalogue.
func TestStepsClassifyAndSelectThroughTheSlot(t *testing.T) {
	slot := guardedSlot()
	cause := errors.New("cause")
	classified := errors.New("classified")
	var selected []string
	var errs []error
	c := Connector{Slot: slot,
		Confirm: func(context.Context, domain.Execution) error { return cause },
		Route: func() Route {
			return Route{
				Contract: func(context.Context, store.Workspace, peer.TaskBinding, authority.Capability) (*workspacect.Contract, error) {
					selected = append(selected, "contract")
					return nil, nil
				},
				Catalogue: func(context.Context, store.Workspace, peer.TaskBinding) (*workspacect.Contract, error) {
					selected = append(selected, "catalogue")
					return nil, nil
				}}
		},
		Bridge: Bridge{
			Failure: func(err error) error { errs = append(errs, err); return classified },
			Checks:  func(w Workspace) Checker { return checkerFake{w} },
		}}
	steps := c.Steps(slot.publication)
	if steps.Confirm(context.Background()) != classified || steps.Unavailable() != classified {
		t.Fatal("unclassified")
	}
	if len(errs) != 2 || errs[0] != cause || !unavailableFailure(errs[1]) {
		t.Fatal(errs)
	}
	if !steps.Bound(client.SelfTestRead) {
		t.Fatal("bound")
	}
	if _, err := steps.Check(context.Background(), client.SelfTestCheckInput{}); err != nil || !slices.Equal(selected, []string{"contract", "catalogue"}) {
		t.Fatal(err, selected)
	}
}
