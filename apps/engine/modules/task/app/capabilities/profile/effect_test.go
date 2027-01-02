package profile

import (
	"context"
	"errors"
	"testing"

	capabilityport "github.com/legrch/farol/apps/engine/modules/task/app/ports/capability"
	clientport "github.com/legrch/farol/apps/engine/modules/task/app/ports/client"
	repoport "github.com/legrch/farol/apps/engine/modules/task/app/ports/repo"
	"github.com/legrch/farol/apps/engine/modules/task/domain"
	"github.com/legrch/farol/apps/engine/modules/task/domain/task"
)

func TestAClientThatDoesNotCloseHoldsBackNoEffect(t *testing.T) {
	for _, next := range []string{"task", "another"} {
		f := newHandoffFixture(t)
		if _, err := f.run(t, f.scope("task"), task.Create); err != nil {
			t.Fatal(err)
		}
		f.opened[0].err = errors.New("does not close")
		scope := f.scope(next)
		scope.Grant.Selection = fixtureSelection{
			binding: fixtureBinding(),
			socket:  "renewed",
		}
		if _, err := f.run(t, scope, task.Continue); err != nil || len(f.opened) != 2 || f.built[1] != clientport.ProfileClient(f.opened[1]) {
			t.Fatal(next, "is held back", err)
		}
		if _, kept := f.profile.clients[f.opened[0]]; !kept {
			t.Fatal("Close would not hear of the client")
		}
	}
}

// A failure with nothing in the journal is a refusal, whatever the client called
// it, and the client that failed is not asked again.
func TestDispatchForgetsAnEffectThatNeverReachedTheJournal(t *testing.T) {
	f := newHandoffFixture(t)
	f.apply = func(context.Context, capabilityport.HandoffEffect) (task.Receipt, error) {
		return task.Receipt{}, domain.ErrUnknown
	}
	for n := range 3 {
		if _, err := f.run(t, f.scope("task"), task.Create); err != domain.ErrUnavailable {
			t.Fatal(err)
		}
		if got := f.retained(t); got.Tasks != 0 || got.Routes != 0 || len(got.Clients) != 0 || f.opened[n].closes != 1 {
			t.Fatal("a refused create was retained", got)
		}
	}
	f.apply = func(context.Context, capabilityport.HandoffEffect) (task.Receipt, error) {
		return task.Receipt{}, domain.ErrUnsupported
	}
	if _, err := f.run(t, f.scope("task"), task.Message); err != domain.ErrUnsupported {
		t.Fatal("refusal replaced", err)
	}
	if got := f.retained(t); got.Tasks != 1 || len(got.Clients) != 0 {
		t.Fatal("the owner of a running task was dropped", got)
	}
}

// A refused continue leaves no route, and its epoch is not used again: it may
// have closed it.
func TestARefusedContinueLeavesNoRoute(t *testing.T) {
	f := newHandoffFixture(t)
	if _, err := f.run(t, f.scope("task"), task.Create); err != nil {
		t.Fatal(err)
	}
	f.apply = func(context.Context, capabilityport.HandoffEffect) (task.Receipt, error) {
		return task.Receipt{}, domain.ErrState
	}
	scope := f.scope("task")
	scope.Turn.TaskEpoch = 2
	used := map[uint64]bool{}
	for range 3 {
		if _, err := f.run(t, scope, task.Continue); err != domain.ErrState {
			t.Fatal(err)
		}
		epoch := f.routes[len(f.routes)-1].scope.TaskEpoch
		if got := f.retained(t); got.Tasks != 1 || got.Routes != 1 || used[epoch] || epoch < 2 {
			t.Fatal("a refused continue was retained, or its epoch used twice", got, epoch)
		}
		used[epoch] = true
	}
	// A control has the route of its turn, which may be read right now.
	if _, err := f.run(t, f.scope("task"), task.Message); err != domain.ErrState || f.retained(t).Routes != 1 {
		t.Fatal("a refused message took the route of the turn", err)
	}
}

// A client was told that the turn ended, and the journal was not. Codex may list the
// turn as running all the same: no press sends a stop for it, over that client or a
// later one. The end of another turn holds no stop back.
func TestAStopIsNotAskedForATurnWhoseEndAClientWasTold(t *testing.T) {
	turn := task.Reference{
		ThreadID: "thread",
		TurnID:   "turn",
	}
	for name, c := range map[string]struct {
		told    task.Reference
		renewed bool
		refused bool
	}{
		"the client is there":  {told: turn, refused: true},
		"the grant is renewed": {told: turn, renewed: true, refused: true},
		"another turn ended": {told: task.Reference{
			ThreadID: "thread",
			TurnID:   "before",
		}},
	} {
		t.Run(name, func(t *testing.T) {
			f := newHandoffFixture(t)
			scope := f.scope("task")
			if _, err := f.run(t, scope, task.Create); err != nil {
				t.Fatal(err)
			}
			applied := 0
			f.apply = func(context.Context, capabilityport.HandoffEffect) (task.Receipt, error) {
				applied++
				return task.Receipt{State: task.Known}, nil
			}
			f.opened[0].ended = c.told
			if c.renewed {
				scope.Grant.Selection = fixtureSelection{
					binding: fixtureBinding(),
					socket:  "renewed",
				}
			}
			for range 2 {
				_, err := f.stop(t, scope, turn)
				if c.refused && (err != domain.ErrState || applied != 0) || !c.refused && (err != nil || applied == 0) {
					t.Fatal(err, applied)
				}
			}
		})
	}
}

// The end is told while a stop is refused, and that refusal costs the client.
func TestAClientGivenUpLeavesTheEndItWasTold(t *testing.T) {
	f := newHandoffFixture(t)
	scope, turn, applied := f.scope("task"), task.Reference{
		ThreadID: "thread",
		TurnID:   "turn",
	}, 0
	receipt := task.Receipt{
		State: task.Rejected,
		Code:  "CODEX_ACTIVE_TURN_REQUIRED",
	}
	f.apply = func(context.Context, capabilityport.HandoffEffect) (task.Receipt, error) {
		applied++
		f.opened[0].ended, f.found = turn, &repoport.OperationRecord{
			Receipt: receipt,
			Settled: true,
		}
		return receipt, nil
	}
	if got, err := f.stop(t, scope, turn); err != nil || got != receipt || f.opened[0].closes != 1 {
		t.Fatal(got, err, f.opened[0].closes)
	}
	f.found = nil
	if _, err := f.stop(t, scope, turn); err != domain.ErrState || applied != 1 {
		t.Fatal("a stop of a turn known to have ended was asked", err, applied)
	}
}
