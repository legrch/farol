package registry

import (
	"testing"

	"github.com/legrch/farol/apps/engine/modules/task/domain/registry"
)

func TestATurnIsMarkedLaunchedAndSettled(t *testing.T) {
	w := opened(t)
	must[*AdmitResult](t)(w.s.Admit(background, AdmitCommand{Origin: FromOwner}))
	begun := must[*BeginResult](t)(w.s.Begin(background, BeginCommand{ID: "id-1", TurnID: w.turnOf("id-1"), Epoch: 1}))
	if begun.Task.Lifecycle != registry.Running || begun.Task.TurnInFlight || w.disk.held().Tasks[0].Lifecycle != registry.Running {
		t.Fatalf("%+v", begun.Task)
	}
	launched := must[*LaunchResult](t)(w.s.Launch(background, LaunchCommand{ID: "id-1", TurnID: w.turnOf("id-1"), Epoch: 1}))
	if !launched.Task.TurnInFlight || launched.Revision != begun.Revision+1 {
		t.Fatalf("%+v", launched)
	}
	saves := w.disk.saves
	// The same report again changes nothing and saves nothing.
	w.launch("id-1", 1)
	if w.disk.saves != saves {
		t.Fatal(w.disk.saves)
	}
	settled := must[*SettleResult](t)(w.s.Settle(background, SettleCommand{ID: "id-1", TurnID: w.turnOf("id-1"), Epoch: 1, Result: registry.TurnCompleted}))
	if settled.Task.TurnInFlight || settled.Task.Lifecycle != registry.Idle || w.disk.held().Revision != settled.Revision {
		t.Fatalf("%+v", settled)
	}
}

func TestAReplacedTurnIsRefused(t *testing.T) {
	w := opened(t)
	w.thread("t")
	w.begin("t", 2)
	w.launch("t", 2)
	before := w.read()
	_, err := w.s.Begin(background, BeginCommand{ID: "t", TurnID: w.turnOf("t"), Epoch: 1})
	refused(t, err, registry.ErrStale)
	_, err = w.s.Launch(background, LaunchCommand{ID: "t", TurnID: w.turnOf("t"), Epoch: 1})
	refused(t, err, registry.ErrStale)
	_, err = w.s.Settle(background, SettleCommand{ID: "t", TurnID: w.turnOf("t"), Epoch: 1, Result: registry.TurnCompleted})
	refused(t, err, registry.ErrStale)
	_, err = w.s.Cancel(background, CancelCommand{ID: "t", TurnID: w.turnOf("t"), Epoch: 1})
	refused(t, err, registry.ErrStale)
	if after := w.read(); after.Revision != before.Revision || !after.Tasks[0].TurnInFlight || after.Tasks[0].Lifecycle != registry.Running {
		t.Fatalf("%+v", after)
	}
	_, err = w.s.Begin(background, BeginCommand{ID: "t", TurnID: w.turnOf("t")})
	refused(t, err, registry.ErrValue)
	_, err = w.s.Begin(background, BeginCommand{ID: "other", TurnID: w.turnOf("other"), Epoch: 1})
	refused(t, err, registry.ErrMissing)
}
