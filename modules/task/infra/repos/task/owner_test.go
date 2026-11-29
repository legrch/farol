package task

import (
	"context"
	"errors"
	"testing"

	"github.com/legrch/farol/modules/task/app/port"
	"github.com/legrch/farol/modules/task/domain/task"
)

func ownerSelection() port.CurrentBinding {
	return port.CurrentBinding{OwnerID: "owner", SessionID: "authority-session", TaskID: "task", TaskEpoch: 1, ParticipantID: "participant", TurnID: "farol-turn"}
}

func TestNewOwnerRefusesMissingStoreAndInvalidTaskID(t *testing.T) {
	j, _ := filesystemFixture(t)
	if _, err := New(nil, "task"); !errors.Is(err, task.ErrUnavailable) {
		t.Fatal(err)
	}
	if _, err := New(j, ""); !errors.Is(err, task.ErrInvalid) {
		t.Fatal(err)
	}
}

func TestSelectBindsTheOwnersTaskAndRoundTripsSelection(t *testing.T) {
	j, _ := filesystemFixture(t)
	o, _ := New(j, "task")
	foreign := ownerSelection()
	foreign.TaskID = "other"
	if r, err := o.Select(foreign); r != nil || !errors.Is(err, task.ErrIdentity) {
		t.Fatal(r, err)
	}
	var nilOwner *Owner
	if _, err := nilOwner.Select(ownerSelection()); !errors.Is(err, task.ErrIdentity) {
		t.Fatal(err)
	}
	r, err := o.Select(ownerSelection())
	if err != nil || r.Selection() != ownerSelection() {
		t.Fatal(r, err)
	}
}

func TestWithCurrentIsNilBeforeAdmissionAndFenceClosesIt(t *testing.T) {
	j, _ := filesystemFixture(t)
	o, _ := New(j, "task")
	r, _ := o.Select(ownerSelection())
	reservationCurrent(t, r, false)
	i, next := filesystemCreate(task.Codex)
	if out, err := r.Admit(filesystemCtx, i, 0, next); err != nil || !out.Claimed {
		t.Fatal(out, err)
	}
	reservationCurrent(t, r, true)
	r.Fence()
	if err := r.WithCurrent(filesystemCtx, func(*port.CurrentBinding) error { return nil }); !errors.Is(err, task.ErrUnavailable) {
		t.Fatal("fenced route still readable", err)
	}
	if err := r.WithCurrent(filesystemCtx, nil); !errors.Is(err, task.ErrUnavailable) {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(filesystemCtx)
	cancel()
	if err := r.WithCurrent(ctx, func(*port.CurrentBinding) error { return nil }); !errors.Is(err, context.Canceled) {
		t.Fatal(err)
	}
}

func TestAnotherBindingCannotFenceTheActiveRoute(t *testing.T) {
	j, _ := filesystemFixture(t)
	o, active, _, _ := reservationOwner(t, j)
	newer := ownerSelection()
	newer.TaskEpoch = 2
	other, err := o.Select(newer)
	if err != nil {
		t.Fatal(err)
	}
	other.Fence() // a different binding is a no-op on the shared gate
	reservationCurrent(t, active, true)
	active.Fence()
	reservationCurrent(t, active, false)
}
