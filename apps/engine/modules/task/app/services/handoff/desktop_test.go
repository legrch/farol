package handoff

import (
	"context"
	"errors"
	"testing"

	"github.com/legrch/farol/apps/engine/modules/task/domain/task"
)

// ownerScript answers the owner's operations with what the test put there.
type ownerScript struct {
	rows    []OwnedRow
	stopped StopResult
	err     error
	stops   []OwnerStop
	// bounded says whether a stop came with a deadline.
	bounded bool
}

func (o *ownerScript) List(context.Context) ([]OwnedRow, error) { return o.rows, o.err }

func (o *ownerScript) Stop(ctx context.Context, c OwnerStop) (*StopResult, error) {
	o.stops = append(o.stops, c)
	_, o.bounded = ctx.Deadline()
	if o.err != nil {
		return nil, o.err
	}
	return &o.stopped, nil
}

func press() OwnerStop {
	return OwnerStop{OperationID: "press", TaskID: named, DispatchID: "dispatch", DeadlineMillis: deadline()}
}

// The owner has their operations whatever the connector is granted.
func TestTheOwnerNeedsNoRight(t *testing.T) {
	for name, rights := range map[string]Rights{"off": {}, "see": {See: true}, "control": {See: true, Control: true}} {
		s := served(rights, &ownerWay{})
		if s.Owner() == nil || s.connector().Sees() != rights.See || s.connector().Controls() != rights.Control {
			t.Fatal(name)
		}
	}
	// Without the owner nothing changes: no right, no run.
	if served(Rights{}, nil).Run != nil || served(Rights{See: true}, nil).Owner() != nil {
		t.Fatal("the owner's operations without an owner")
	}
}

func TestAnOwnersCallIsBoundedAndTellsWhatItsOperationDid(t *testing.T) {
	s := served(Rights{}, &ownerWay{})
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
	s := served(Rights{}, &ownerWay{})
	late := press()
	late.DeadlineMillis = "1"
	if out, err := s.Owner().Stop(context.Background(), late); out != nil || !errors.Is(err, task.ErrInvalid) || s.opens != 0 {
		t.Fatal(out, err, s.opens)
	}
	// Nothing was called, so the end of the run has no lifetime to end.
	if err := s.Retire(context.Background()); err != nil || s.retired.Load() != 0 {
		t.Fatal(err, s.retired.Load())
	}
	if rows, err := s.Owner().List(context.Background()); rows != nil || err != task.ErrUnavailable || s.opens != 0 {
		t.Fatal("answered after the end", rows, err)
	}
}

func TestTheEndOfTheRunEndsWhatTheOwnerOpened(t *testing.T) {
	s := served(Rights{}, &ownerWay{})
	if _, err := s.Owner().List(context.Background()); err != nil || s.opens != 1 {
		t.Fatal(err, s.opens)
	}
	if err := s.Retire(context.Background()); err != nil || s.retired.Load() != 1 {
		t.Fatal(err, s.retired.Load())
	}
}

// An opening that was not plainly refused may hide what this call repeats.
func TestAnOwnersCallOverAnUnprovedOpeningIsUnknown(t *testing.T) {
	s := served(Rights{}, &ownerWay{})
	s.opening = errors.New("journal said nothing")
	if out, err := s.Owner().Stop(context.Background(), press()); out != nil || err != task.ErrUnknown || len(s.owner.stops) != 0 {
		t.Fatal(out, err)
	}
}
