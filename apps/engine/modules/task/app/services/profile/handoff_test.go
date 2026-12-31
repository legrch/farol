package profile

import (
	"context"
	"testing"

	"github.com/legrch/farol/apps/engine/modules/task/app/ports/capability"
	clientport "github.com/legrch/farol/apps/engine/modules/task/app/ports/client"
	"github.com/legrch/farol/apps/engine/modules/task/app/ports/peer"
	"github.com/legrch/farol/apps/engine/modules/task/app/ports/repo"
	"github.com/legrch/farol/apps/engine/modules/task/domain/codex"
	"github.com/legrch/farol/apps/engine/modules/task/domain/task"
)

// handoffFixture is a lifetime whose turns do what the test scripts.
type handoffFixture struct {
	*fixture
	handoff *Handoff
	apply   func(context.Context, capability.HandoffEffect) (task.Receipt, error)
	built   []clientport.ProfileClient
	effects []bool
	caller  error
}

type handoffTurn struct {
	capability.HandoffTurn
	f *handoffFixture
}

func (t handoffTurn) Apply(ctx context.Context, effect capability.HandoffEffect) (task.Receipt, error) {
	return t.f.apply(ctx, effect)
}

func newHandoffFixture(t *testing.T) *handoffFixture {
	t.Helper()
	return newHandoffOver(t, newFixture(t))
}

// newHandoffOver serves the handoff over the lifetime of an existing fixture.
func newHandoffOver(t *testing.T, over *fixture) *handoffFixture {
	t.Helper()
	f := &handoffFixture{fixture: over}
	f.apply = func(context.Context, capability.HandoffEffect) (task.Receipt, error) {
		return task.Receipt{State: task.Known}, nil
	}
	handoff, err := NewHandoff(f.service, buildFunc(func(_ repo.SelectedJournal, over clientport.ProfileClient, _ peer.Authority, effects bool) (capability.HandoffTurn, error) {
		f.built, f.effects = append(f.built, over), append(f.effects, effects)
		return handoffTurn{f: f}, nil
	}))
	if err != nil {
		t.Fatal(err)
	}
	f.handoff = handoff
	return f
}

func (f *handoffFixture) scope(id string) capability.HandoffScope {
	return capability.HandoffScope{
		Turn: task.CurrentBinding{OwnerID: "owner", SessionID: "session", TaskID: id, TaskEpoch: 1, ParticipantID: "participant", TurnID: "turn"},
		Grant: &capability.HandoffGrant{Origin: codex.ProfileOrigin{ProfileID: "profile", BackendGeneration: "generation", OwnerID: "owner"},
			Selection: fixtureSelection{binding: fixtureBinding()}, Authority: f.authority, See: true, Control: true},
	}
}

func (f *handoffFixture) claim(t *testing.T, operation string) func() {
	t.Helper()
	release, err := f.handoff.Claim(operation, func(context.Context) error { f.log("caller"); return f.caller })
	if err != nil {
		t.Fatal(err)
	}
	return release
}

// run dispatches one claimed effect.
func (f *handoffFixture) run(t *testing.T, scope capability.HandoffScope, action task.Action) (task.Receipt, error) {
	t.Helper()
	defer f.claim(t, "operation")()
	return f.handoff.Dispatch(context.Background(), scope, capability.HandoffEffect{Action: action, OperationID: "operation", TaskID: scope.Turn.TaskID})
}

// stop dispatches one claimed stop of exactly this turn.
func (f *handoffFixture) stop(t *testing.T, scope capability.HandoffScope, turn task.Reference) (task.Receipt, error) {
	t.Helper()
	defer f.claim(t, "operation")()
	return f.handoff.Dispatch(context.Background(), scope, capability.HandoffEffect{Action: task.Cancel, OperationID: "operation", TaskID: scope.Turn.TaskID, Expected: turn})
}

// boundary calls the client's hook from inside a dispatch, where the client
// stands before its first byte.
func (f *handoffFixture) boundary(t *testing.T, action task.Action, change func(*fixtureRoute, *task.Intent)) error {
	t.Helper()
	scope := f.scope("task")
	b := scope.Turn
	intent := task.Intent{OperationID: "operation", TaskID: b.TaskID, Action: action, Binding: fixtureBinding(), Admission: task.AdmissionBinding{OwnerID: b.OwnerID, SessionID: b.SessionID, TaskID: b.TaskID, TaskEpoch: b.TaskEpoch, ParticipantID: b.ParticipantID, TurnID: b.TurnID}}
	if action != task.Create {
		intent.Expected = task.Reference{ThreadID: "thread", TurnID: "provider-turn"}
	}
	state := task.AdmissionActive
	if action == task.Cancel {
		intent.ExactDispatchID, state = "dispatch", task.AdmissionRevoked
	}
	var refused error
	f.apply = func(ctx context.Context, _ capability.HandoffEffect) (task.Receipt, error) {
		route := f.routes[len(f.routes)-1]
		op, current := repo.Operation{Intent: intent}, b
		route.op, route.current = &op, &current
		route.state = &repo.Snapshot{Pending: intent.OperationID, Task: task.Task{ID: intent.TaskID, Binding: intent.Binding, Admission: task.ExecutionAdmission{Binding: intent.Admission, State: state}, Run: task.Run{DispatchID: "dispatch", Reference: intent.Expected, Lifecycle: task.Running}}}
		if change != nil {
			change(route, &intent)
		}
		f.calls = nil
		refused = f.dispatch(ctx, intent)
		return task.Receipt{State: task.Known}, nil
	}
	if _, err := f.run(t, scope, action); err != nil {
		t.Fatal(err)
	}
	return refused
}

func TestClaimHoldsAnOperationForOneCall(t *testing.T) {
	f := newHandoffFixture(t)
	release := f.claim(t, "operation")
	if again, err := f.handoff.Claim("operation", func(context.Context) error { return nil }); again != nil || err != capability.ErrHandoffHeld {
		t.Fatal("claimed twice", err)
	}
	f.claim(t, "other")()
	if !f.handoff.Claimed("operation") || f.handoff.Claimed("other") {
		t.Fatal("claim of the wrong operation")
	}
	release()
	f.claim(t, "operation")()
	for name, refused := range map[string]func() (func(), error){
		"caller": func() (func(), error) { return f.handoff.Claim("operation", nil) },
		"id":     func() (func(), error) { return f.handoff.Claim("", func(context.Context) error { return nil }) },
		"closed": func() (func(), error) {
			f.closed.Store(true)
			return f.handoff.Claim("operation", func(context.Context) error { return nil })
		},
	} {
		if name == "closed" {
			defer f.closed.Store(false)
		}
		if release, err := refused(); release != nil || err == nil {
			t.Fatal(name, "claimed")
		}
	}
}

func TestHoldLetsOneInAndGivesUpWithItsCall(t *testing.T) {
	f := newHandoffFixture(t)
	release, err := f.handoff.Hold(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	if f.handoff.TryHold(ctx) != nil {
		t.Fatal("entered beside another without a wait")
	}
	waited := make(chan error, 1)
	go func() { _, err := f.handoff.Hold(ctx); waited <- err }()
	cancel()
	if err := <-waited; err != task.ErrUnavailable {
		t.Fatal("entered beside another", err)
	}
	release()
	if release = f.handoff.TryHold(context.Background()); release == nil {
		t.Fatal("still held after the release")
	}
	release()
	if release, err = f.handoff.Hold(context.Background()); err != nil {
		t.Fatal(err)
	}
	release()
}

func TestStandingFollowsTheAdmissionOfThisRun(t *testing.T) {
	f := newHandoffFixture(t)
	scope := f.scope("task")
	if f.handoff.Standing(context.Background(), scope.Turn) {
		t.Fatal("an unselected turn stands")
	}
	if _, err := f.run(t, scope, task.Create); err != nil {
		t.Fatal(err)
	}
	if f.handoff.Standing(context.Background(), scope.Turn) {
		t.Fatal("standing without an admission")
	}
	f.routes[0].current = &scope.Turn
	if !f.handoff.Standing(context.Background(), scope.Turn) {
		t.Fatal("a held admission does not stand")
	}
}
