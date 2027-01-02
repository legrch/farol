package registry

import (
	"testing"
	"time"

	"github.com/legrch/farol/apps/engine/modules/chat/domain/conversation"
	"github.com/legrch/farol/apps/engine/modules/chat/domain/turn"
)

func TestADrainedServiceTakesResultsAndNoNewWork(t *testing.T) {
	w, id := running(t)
	quiet := w.admit()
	drained := must[*DrainRegistryResult](t)(w.s.DrainRegistry(background))
	if drained.Revision != w.read().Revision {
		t.Fatalf("%+v", drained)
	}
	saves, holds := w.disk.saves, w.lease.count
	label, on := "label", true
	for name, call := range map[string]func() error{
		"admit": func() error { _, err := w.s.AdmitTask(background); return err },
		"rename": func() error {
			_, err := w.s.EditTask(background, EditTaskCommand{
				ID:     id,
				TurnID: w.turnOf(id),
				Label:  &label,
			})
			return err
		},
		"pin": func() error {
			_, err := w.s.EditTask(background, EditTaskCommand{
				ID:     id,
				TurnID: w.turnOf(id),
				Pinned: &on,
			})
			return err
		},
		"close": func() error {
			_, err := w.s.RemoveTask(background, RemoveTaskCommand{
				ID:     quiet,
				TurnID: w.turnOf(quiet),
			})
			return err
		},
	} {
		refused(t, call(), errDraining)
		if w.disk.saves != saves || w.lease.count != holds {
			t.Fatal(name, w.disk.saves, w.lease.count)
		}
	}
	// What was already started still reports.
	if err := w.cancelled(w.ticket(id), turn.CancelUnknown); err != nil {
		t.Fatal(err)
	}
	w.lifecycle(id, conversation.Unknown)
	seen := conversation.ActivityUnknown
	must[*ObserveTaskResult](t)(w.s.ObserveTask(background, ObserveTaskCommand{
		ID:       quiet,
		TurnID:   w.turnOf(quiet),
		Activity: &seen,
	}))
	// It is not reversible: opening again only answers the state.
	must[*OpenRegistryResult](t)(w.s.OpenRegistry(background, OpenRegistryCommand{}))
	_, err := w.s.AdmitTask(background)
	refused(t, err, errDraining)
}

func TestDrainAnswersOnlyWhenTheRunningSaveHasEnded(t *testing.T) {
	w := opened(t)
	saving, finish := make(chan struct{}), make(chan struct{})
	w.disk.during = func() {
		close(saving)
		<-finish
	}
	admitted := make(chan error, 1)
	go func() {
		_, err := w.s.AdmitTask(background)
		admitted <- err
	}()
	<-saving
	drained := make(chan *DrainRegistryResult, 1)
	go func() {
		result, _ := w.s.DrainRegistry(background)
		drained <- result
	}()
	select {
	case result := <-drained:
		t.Fatalf("drained during a save: %+v", result)
	case <-time.After(100 * time.Millisecond):
	}
	close(finish)
	if result := <-drained; result == nil || result.Revision != 1 {
		t.Fatalf("%+v", result)
	}
	if err := <-admitted; err != nil {
		t.Fatal(err)
	}
}
