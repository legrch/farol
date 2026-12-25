package registry

import (
	"testing"
	"time"

	"github.com/legrch/farol/apps/engine/modules/task/domain/registry"
)

// within fails a call that waits for a lock it must not need.
func within(t *testing.T, call func()) {
	t.Helper()
	done := make(chan struct{})
	go func() {
		defer close(done)
		call()
	}()
	select {
	case <-done:
	case <-time.After(5 * time.Second):
		t.Fatal("blocked")
	}
}

func TestADrainedServiceTakesResultsAndNoNewWork(t *testing.T) {
	w, id := running(t)
	quiet, agented := w.admit(), w.admit()
	must[*ObserveResult](t)(w.s.Observe(background, ObserveCommand{ID: agented, TurnID: w.turnOf(agented), Agent: agent(registry.AgentRunning)}))
	drained := must[*DrainResult](t)(w.s.Drain(background, DrainCommand{}))
	if drained.Revision != w.read().Revision {
		t.Fatalf("%+v", drained)
	}
	saves, holds := w.disk.saves, w.lease.count
	label, on := "label", true
	for name, call := range map[string]func() error{
		"admit": func() error { _, err := w.s.Admit(background, AdmitCommand{}); return err },
		"rename": func() error {
			_, err := w.s.Edit(background, EditCommand{ID: id, TurnID: w.turnOf(id), Label: &label})
			return err
		},
		"pin": func() error {
			_, err := w.s.Edit(background, EditCommand{ID: id, TurnID: w.turnOf(id), Pinned: &on})
			return err
		},
		"close": func() error {
			_, err := w.s.Remove(background, RemoveCommand{ID: quiet, TurnID: w.turnOf(quiet)})
			return err
		},
	} {
		refused(t, call(), ErrDraining)
		if w.disk.saves != saves || w.lease.count != holds {
			t.Fatal(name, w.disk.saves, w.lease.count)
		}
	}
	// What was already started still reports.
	if err := w.cancelled(w.ticket(id), registry.CancelUnknown); err != nil {
		t.Fatal(err)
	}
	w.lifecycle(id, registry.Unknown)
	must[*ObserveResult](t)(w.s.Observe(background, ObserveCommand{ID: agented, TurnID: w.turnOf(agented), Agent: agent(registry.AgentCancelled)}))
	// It is not reversible: opening again only answers the state.
	must[*OpenResult](t)(w.s.Open(background, OpenCommand{}))
	_, err := w.s.Admit(background, AdmitCommand{})
	refused(t, err, ErrDraining)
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
		_, err := w.s.Admit(background, AdmitCommand{})
		admitted <- err
	}()
	<-saving
	drained := make(chan *DrainResult, 1)
	go func() {
		result, _ := w.s.Drain(background, DrainCommand{})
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
