package handoff

import (
	"context"
	"errors"
	"sync/atomic"
	"testing"

	handoffcap "github.com/legrch/farol/apps/engine/modules/task/app/capabilities/handoff"
	"github.com/legrch/farol/apps/engine/modules/task/app/ports/capability"
	"github.com/legrch/farol/apps/engine/modules/task/domain/task"
	"github.com/legrch/farol/tests/support/handofffixture"
)

func press() OwnerStop {
	return OwnerStop{OperationID: "press", TaskID: named, DispatchID: "dispatch", DeadlineMillis: deadline()}
}

// The owner has their operations whatever the connector is granted.
func TestTheOwnerNeedsNoRight(t *testing.T) {
	for name, rights := range map[string]task.HandoffRights{"off": {}, "see": {See: true}, "control": {See: true, Control: true}} {
		s := ownedOver(t, rights, &handofffixture.OwnerWay{})
		c := Rights(served(t, rights).connector())
		if s.Owner() == nil || c.See != rights.See || c.Controls() != rights.Control {
			t.Fatal(name)
		}
	}
	// Without the owner nothing changes.
	if ownedOver(t, task.HandoffRights{}, nil).Run != nil || ownedOver(t, task.HandoffRights{See: true}, nil).Owner() != nil {
		t.Fatal("the owner's operations without an owner")
	}
}

func TestAnOwnersCallIsBoundedAndTellsWhatItsOperationDid(t *testing.T) {
	s := ownedOver(t, task.HandoffRights{}, &handofffixture.OwnerWay{})
	s.owner.rows = []OwnedRow{{Folder: "/fixture/project"}}
	if rows, err := s.Owner().List(context.Background()); err != nil || len(rows) != 1 || rows[0].Folder != "/fixture/project" {
		t.Fatal(rows, err)
	}
	s.owner.stopped = StopResult{TaskID: named, Requested: true, Receipt: task.Receipt{State: task.Uncertain}}
	asked := press()
	out, err := s.Owner().Stop(context.Background(), asked)
	if err != nil || *out != s.owner.stopped || !s.owner.bounded || len(s.owner.stops) != 1 || s.owner.stops[0] != asked {
		t.Fatal(out, err, s.owner.stops)
	}
	// No slot, lease or grant was asked.
	if len(s.slotted.kinds) != 0 || s.grants.asked != 0 {
		t.Fatal("a lease or a grant was asked", s.slotted.kinds, s.grants.asked)
	}
	for _, want := range []error{task.ErrUnavailable, task.ErrNotFound, errors.Join(task.ErrUnknown, task.ErrNotFound)} {
		s.owner.err = want
		if out, err := s.Owner().Stop(context.Background(), press()); out != nil || err != want {
			t.Fatal(out, err)
		}
		if rows, err := s.Owner().List(context.Background()); rows != nil || err != want {
			t.Fatal(rows, err)
		}
	}
}

func TestAnOwnersStopOutOfTimeOpensNothing(t *testing.T) {
	s := ownedOver(t, task.HandoffRights{}, &handofffixture.OwnerWay{})
	late := press()
	late.DeadlineMillis = "1"
	if out, err := s.Owner().Stop(context.Background(), late); out != nil || !errors.Is(err, task.ErrInvalid) || s.opens != 0 {
		t.Fatal(out, err, s.opens)
	}
	// Nothing was called, so the end of the run has no lifetime to end.
	if err := s.lifetime.Retire(context.Background()); err != nil || s.retired.Load() != 0 {
		t.Fatal(err, s.retired.Load())
	}
	if rows, err := s.Owner().List(context.Background()); rows != nil || err != task.ErrUnavailable || s.opens != 0 {
		t.Fatal("answered after the end", rows, err)
	}
}

func TestTheEndOfTheRunEndsWhatTheOwnerOpened(t *testing.T) {
	s := ownedOver(t, task.HandoffRights{}, &handofffixture.OwnerWay{})
	if _, err := s.Owner().List(context.Background()); err != nil || s.opens != 1 {
		t.Fatal(err, s.opens)
	}
	if err := s.lifetime.Retire(context.Background()); err != nil || s.retired.Load() != 1 {
		t.Fatal(err, s.retired.Load())
	}
}

// An opening that was not plainly refused may hide what this call repeats.
func TestAnOwnersCallOverAnUnprovedOpeningIsUnknown(t *testing.T) {
	s := ownedOver(t, task.HandoffRights{}, &handofffixture.OwnerWay{})
	s.opening = errors.New("journal said nothing")
	if out, err := s.Owner().Stop(context.Background(), press()); out != nil || err != task.ErrUnknown || len(s.owner.stops) != 0 {
		t.Fatal(out, err)
	}
}

// running is the owner's front over the real run, whose lifetime a test counts.
type running struct {
	*Run
	lifetime *handoffcap.Capability
	owner    *ownerScript
	grants   *granting
	slotted  *slotted
	opens    int
	opening  error
	retired  atomic.Int32
}

func ownedOver(t *testing.T, rights task.HandoffRights, ways capability.HandoffOwners) *running {
	t.Helper()
	e := handofffixture.Start(t)
	s := &running{owner: &ownerScript{}, grants: &granting{sandbox: "workspace-write"}, slotted: &slotted{}}
	s.lifetime = handoffcap.New(handoffcap.Dependencies{Rights: rights, Clock: wall{}, WithDeadline: context.WithDeadline,
		Open: func(func()) (capability.HandoffParts, error) {
			s.opens++
			if s.opening != nil {
				return capability.HandoffParts{}, s.opening
			}
			return e.Ports(e.Saved, func() {}), nil
		},
		Retire: func(ctx context.Context, join func(context.Context) bool) error {
			s.retired.Add(1)
			join(ctx)
			return nil
		}})
	s.Run = NewRun(RunDependencies{Run: s.lifetime, Ways: ways, Budget: handofffixture.Deadlines(), Clock: wall{}})
	if s.Run == nil {
		return s
	}
	s.owned = func() (ownedTasks, error) {
		_, err := s.lifetime.Open()
		return s.owner, err
	}
	return s
}
