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
	w := turn(t)
	w.thread("quiet")
	w.settle("quiet", 1, registry.TurnCompleted)
	w.thread("agent")
	w.settle("agent", 1, registry.TurnCompleted)
	must[*ObserveResult](t)(w.s.Observe(background, ObserveCommand{ID: "agent", TurnID: w.turnOf("agent"), AgentStart: agent(registry.AgentRunning)}))
	drained := must[*DrainResult](t)(w.s.Drain(background, DrainCommand{}))
	if drained.Revision != w.read().Revision || len(drained.Running) != 2 || drained.Running[0].ID != "t" || drained.Running[1].ID != "agent" {
		t.Fatalf("%+v", drained.Running)
	}
	saves, holds := w.disk.saves, w.lease.count
	label, on := "label", true
	for name, call := range map[string]func() error{
		"admit": func() error { _, err := w.s.Admit(background, AdmitCommand{Origin: FromOwner}); return err },
		"begin": func() error {
			_, err := w.s.Begin(background, BeginCommand{ID: "t", TurnID: w.turnOf("t"), Epoch: 2})
			return err
		},
		"launch": func() error {
			_, err := w.s.Launch(background, LaunchCommand{ID: "t", TurnID: w.turnOf("t"), Epoch: 2})
			return err
		},
		"agent start": func() error {
			_, err := w.s.Observe(background, ObserveCommand{ID: "quiet", TurnID: w.turnOf("quiet"), AgentStart: agent(registry.AgentRunning)})
			return err
		},
		"rename": func() error {
			_, err := w.s.Edit(background, EditCommand{ID: "t", TurnID: w.turnOf("t"), Label: &label})
			return err
		},
		"pin": func() error {
			_, err := w.s.Edit(background, EditCommand{ID: "t", TurnID: w.turnOf("t"), Pinned: &on})
			return err
		},
		"close": func() error {
			_, err := w.s.Remove(background, RemoveCommand{ID: "quiet", TurnID: w.turnOf("quiet")})
			return err
		},
	} {
		refused(t, call(), ErrDraining)
		if w.disk.saves != saves || w.lease.count != holds {
			t.Fatal(name, w.disk.saves, w.lease.count)
		}
	}
	// What was already started still reports.
	if err := w.cancelled(w.ticket("t", 1), 1, registry.CancelUnknown); err != nil {
		t.Fatal(err)
	}
	w.settle("t", 1, registry.TurnCompleted)
	w.lifecycle("t", registry.Unknown)
	must[*ObserveResult](t)(w.s.Observe(background, ObserveCommand{ID: "agent", TurnID: w.turnOf("agent"), Agent: agent(registry.AgentCancelled)}))
	if again := must[*DrainResult](t)(w.s.Drain(background, DrainCommand{})); len(again.Running) != 0 {
		t.Fatalf("%+v", again.Running)
	}
	// It is not reversible: opening again only answers the state.
	must[*OpenResult](t)(w.s.Open(background, OpenCommand{}))
	_, err := w.s.Admit(background, AdmitCommand{Origin: FromOwner})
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
		_, err := w.s.Admit(background, AdmitCommand{Origin: FromThread, Thread: "t", Epoch: 1})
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
	if result := <-drained; result == nil || len(result.Running) != 1 || result.Revision != 1 {
		t.Fatalf("%+v", result)
	}
	if err := <-admitted; err != nil {
		t.Fatal(err)
	}
}
