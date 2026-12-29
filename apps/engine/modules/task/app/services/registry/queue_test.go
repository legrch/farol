package registry

import (
	"testing"

	"github.com/legrch/farol/apps/engine/modules/task/domain/registry"
)

func TestDebtKeepsTransitionsAndStopsAtUnknown(t *testing.T) {
	for _, lost := range []bool{false, true} {
		w := opened(t)
		id := w.admit()
		for range 50 {
			for _, a := range []registry.Activity{registry.ActivityRunning, registry.ActivityIdle} {
				w.disk.next = func(registry.Stored) error { return unsaved }
				result := must[*ObserveResult](t)(w.s.Observe(background, ObserveCommand{ID: id, TurnID: w.turnOf(id), Activity: &a}))
				if !result.Pending || result.Task.Lifecycle != registry.Unknown {
					t.Fatal(result)
				}
			}
		}
		if len(w.s.debt[id]) != 2 {
			t.Fatal(w.s.debt)
		}
		if lost {
			w.disk.unsynced = true
			_, err := w.s.Drain(background, DrainCommand{})
			refused(t, err, ErrUnconfirmed)
			saves := w.disk.saves
			_, err = w.s.Drain(background, DrainCommand{})
			refused(t, err, ErrUnconfirmed)
			if w.disk.saves != saves {
				t.Fatal("repeated an unknown write")
			}
		} else {
			must[*DrainResult](t)(w.s.Drain(background, DrainCommand{}))
			w.lifecycle(id, registry.Completed)
		}
	}
}

func TestDebtStaysWithItsTaskAndEndsOnClose(t *testing.T) {
	w := opened(t)
	id, other := w.admit(), w.admit()
	running := registry.ActivityRunning
	w.disk.next = func(registry.Stored) error { return unsaved }
	must[*ObserveResult](t)(w.s.Observe(background, ObserveCommand{ID: id, TurnID: w.turnOf(id), Activity: &running}))
	label := "Other"
	must[*EditResult](t)(w.s.Edit(background, EditCommand{ID: other, TurnID: w.turnOf(other), Label: &label}))
	if !w.read().Pending || w.disk.held().Tasks[0].Lifecycle != registry.Idle {
		t.Fatal("another task paid the debt")
	}
	w.disk.next = func(registry.Stored) error { return unsaved }
	must[*RemoveResult](t)(w.s.Remove(background, RemoveCommand{ID: id, TurnID: w.turnOf(id)}))
	if w.read().Pending || len(w.disk.held().Tasks) != 1 {
		t.Fatal("closed debt")
	}
}

func TestCancelUnknownPrecedesIdle(t *testing.T) {
	w, id := running(t)
	ticket := w.ticket(id)
	w.disk.next = func(registry.Stored) error { return unsaved }
	if err := w.cancelled(ticket, registry.CancelUnknown); err != nil {
		t.Fatal(err)
	}
	idle := registry.ActivityIdle
	w.disk.next = func(registry.Stored) error { return unsaved }
	must[*ObserveResult](t)(w.s.Observe(background, ObserveCommand{ID: id, TurnID: w.turnOf(id), Activity: &idle}))
	must[*DrainResult](t)(w.s.Drain(background, DrainCommand{}))
	w.lifecycle(id, registry.Unknown)
	if w.disk.held().Tasks[0].Lifecycle != registry.Unknown {
		t.Fatal("idle resolved an unknown cancel")
	}
}

func TestAnEditWaitsForTheReport(t *testing.T) {
	w := opened(t)
	id := w.admit()
	activity := registry.ActivityRunning
	w.disk.next = func(registry.Stored) error { return unsaved }
	must[*ObserveResult](t)(w.s.Observe(background, ObserveCommand{ID: id, TurnID: w.turnOf(id), Activity: &activity}))
	w.disk.next = func(registry.Stored) error { return unsaved }
	label := "Later"
	cmd := EditCommand{ID: id, TurnID: w.turnOf(id), Label: &label}
	_, err := w.s.Edit(background, cmd)
	refused(t, err, ErrUnavailable)
	if !w.read().Pending || w.disk.held().Tasks[0].Label == label {
		t.Fatal("edit passed a report")
	}
	got := must[*EditResult](t)(w.s.Edit(background, cmd))
	if got.Task.Lifecycle != registry.Running || got.Task.Label != label {
		t.Fatal(got)
	}
}
