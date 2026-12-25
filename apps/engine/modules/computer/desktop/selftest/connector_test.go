package selftest

import (
	"context"
	"testing"

	"github.com/legrch/farol/apps/engine/modules/computer/app/ports/capability"
	"github.com/legrch/farol/apps/engine/modules/computer/app/ports/repo"
	selftestsvc "github.com/legrch/farol/apps/engine/modules/computer/app/services/selftest"
	mutationct "github.com/legrch/farol/apps/engine/modules/computer/contracts/mutation"
	workspacect "github.com/legrch/farol/apps/engine/modules/computer/contracts/workspace"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/authority"
	domain "github.com/legrch/farol/apps/engine/modules/computer/domain/connector"
	state "github.com/legrch/farol/apps/engine/modules/computer/domain/mutation"
)

// slotFake is one connector slot with settable presence facts.
type slotFake struct {
	present, guarded, attached bool
	publication                domain.Publication
	execution                  domain.Execution
}

func (s *slotFake) Present() bool                   { return s.present }
func (s *slotFake) Guarded() bool                   { return s.guarded }
func (s *slotFake) Attached() bool                  { return s.attached }
func (s *slotFake) Publication() domain.Publication { return s.publication }
func (s *slotFake) Execution() domain.Execution     { return s.execution }
func (s *slotFake) Binding() domain.Binding         { return domain.Binding{} }
func (s *slotFake) Host() repo.ConnectorHost        { return repo.ConnectorHost{} }
func (s *slotFake) Sealed() authority.Approval      { return authority.Approval{} }
func (s *slotFake) Routed() bool                    { return s.attached }
func (s *slotFake) Ready() bool                     { return s.present }
func (s *slotFake) Admit(context.Context, authority.Capability) (capability.Execution, error) {
	return nil, nil
}
func (s *slotFake) Current(context.Context, func(bool) error) error { return nil }

func guardedSlot() *slotFake {
	return &slotFake{present: true, guarded: true, attached: true, publication: domain.Publication{Generation: "3"}, execution: domain.Execution{TaskEpoch: "7"}}
}

func invalidFailure(err error) bool {
	failure, ok := err.(*mutationct.Failure)
	return ok && failure.Code == "COMPUTER_INVALID_REQUEST" && failure.Source == "contract" && failure.Retry == "never"
}

func unavailableFailure(err error) bool {
	failure, ok := err.(*workspacect.Failure)
	want := workspacect.StoreUnavailable().(*workspacect.Failure)
	return ok && *failure == *want
}

func TestZeroConnectorRefusesEveryOperation(t *testing.T) {
	slot := guardedSlot()
	publication := slot.publication
	ctx := context.Background()
	for _, c := range []Connector{{}, {Slot: slot}} {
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
		if out, err := c.Observe(ctx, state.SelfTestBinding{}); out.Status != "unknown" || !invalidFailure(err) {
			t.Fatal("observe", out, err)
		}
		if c.Operations().MarkerRepository() != nil {
			t.Fatal("marker repository without an owner")
		}
		if c.Operations().Owner() != (selftestsvc.Owner{}) {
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
		"replaced":  {publication: domain.Publication{Generation: "4"}, present: true, guarded: true},
	} {
		if out, err := (Connector{Slot: slot}).Reserved("work", "op", publication); out != nil || !invalidFailure(err) {
			t.Fatal(name, out, err)
		}
	}
	if out, err := (Connector{Slot: guardedSlot()}).Reserved("work", "op", publication); out != nil || !unavailableFailure(err) {
		t.Fatal("owner", out, err)
	}
}

func TestOpeningIsReadyOnlyOnTheExactJoinedSlot(t *testing.T) {
	slot := guardedSlot()
	publication := slot.publication
	var confirmed []domain.Execution
	var authorized []domain.Publication
	joined := true
	c := Connector{Slot: slot, Joined: func() bool { return joined },
		Identity: func() selftestsvc.Owner { return selftestsvc.Owner{OwnerID: "owner"} },
		Confirm: func(_ context.Context, e domain.Execution) error {
			confirmed = append(confirmed, e)
			return nil
		},
		Authority: func(_ context.Context, p domain.Publication) error {
			authorized = append(authorized, p)
			return nil
		}}
	open := c.opening(Owner{}, "work", "op", publication)
	if !open.Ready || open.OperationID != "op" || open.Workspace != "work" || open.Generation != "3" || open.Owner.OwnerID != "owner" || open.Repository != nil {
		t.Fatalf("%+v", open)
	}
	if open.Confirm(context.Background()) != nil || open.Authority(context.Background()) != nil {
		t.Fatal("checks refused")
	}
	if len(confirmed) != 1 || confirmed[0] != slot.execution || len(authorized) != 1 || authorized[0] != publication {
		t.Fatal(confirmed, authorized)
	}
	if open.Origin != c.opening(Owner{}, "work", "op", publication).Origin {
		t.Fatal("same slot and publication are one origin")
	}
	for name, change := range map[string]func(){
		"not joined": func() { joined = false },
		"unguarded":  func() { joined, slot.guarded = true, false },
		"absent":     func() { slot.guarded, slot.present = true, false },
		"replaced":   func() { slot.present, slot.publication = true, domain.Publication{Generation: "4"} },
	} {
		slot.present, slot.guarded, slot.publication, joined = true, true, publication, true
		change()
		if c.opening(Owner{}, "work", "op", publication).Ready {
			t.Fatal(name)
		}
	}
}
