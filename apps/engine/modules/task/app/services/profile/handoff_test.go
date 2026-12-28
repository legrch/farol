package profile

import (
	"context"
	"errors"
	"strings"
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
	f := &handoffFixture{fixture: newFixture(t)}
	f.apply = func(context.Context, capability.HandoffEffect) (task.Receipt, error) {
		return task.Receipt{State: task.Known}, nil
	}
	handoff, err := NewHandoff(f.service, func(_ repo.SelectedJournal, over clientport.ProfileClient, _ peer.Authority, effects bool) (capability.HandoffTurn, error) {
		f.built, f.effects = append(f.built, over), append(f.effects, effects)
		return handoffTurn{f: f}, nil
	})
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
		route.state = &repo.Snapshot{Pending: intent.OperationID, Task: task.Task{ID: intent.TaskID, Binding: intent.Binding, DispatchID: "dispatch", Reference: intent.Expected,
			Lifecycle: task.Running, Admission: task.ExecutionAdmission{Binding: intent.Admission, State: state}}}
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

// The caller of a task without a Chat turn is asked where the parent of a Chat
// task is, last before the route answers from memory. A stop has already
// revoked the admission that WithCurrent would ask for.
func TestRecheckDispatchAsksTheCallerOfAParentlessTaskLast(t *testing.T) {
	for action, want := range map[task.Action]string{
		task.Create:   "lookup recheck caller current caller sendable",
		task.Continue: "lookup recheck caller current caller sendable",
		task.Message:  "lookup read recheck caller current caller sendable",
		task.Cancel:   "lookup read recheck caller caller sendable",
	} {
		f := newHandoffFixture(t)
		if err := f.boundary(t, action, nil); err != nil {
			t.Fatal(action, err)
		}
		if got := strings.Join(f.calls, " "); got != want || f.asked != action {
			t.Fatal(action, "order", got, f.asked)
		}
	}
}

func TestRecheckDispatchOfAParentlessTaskRefuses(t *testing.T) {
	broken := errors.New("broken")
	for name, c := range map[string]struct {
		want   error
		change func(*handoffFixture, *fixtureRoute, *task.Intent)
	}{
		"caller-withdrawn": {broken, func(f *handoffFixture, _ *fixtureRoute, _ *task.Intent) { f.caller = broken }},
		"caller-missing": {task.ErrUnavailable, func(f *handoffFixture, _ *fixtureRoute, _ *task.Intent) {
			delete(f.service.callers, "operation")
		}},
		"grant-withdrawn": {broken, func(f *handoffFixture, _ *fixtureRoute, _ *task.Intent) { f.authority.recheck = broken }},
		"foreign-parent": {task.ErrIdentity, func(_ *handoffFixture, _ *fixtureRoute, i *task.Intent) {
			i.Parent = task.Parent{ThreadID: "a", TurnID: "b"}
		}},
		"not-pending":    {task.ErrState, func(_ *handoffFixture, r *fixtureRoute, _ *task.Intent) { r.state.Pending = "other" }},
		"ended":          {task.ErrState, func(_ *handoffFixture, r *fixtureRoute, _ *task.Intent) { r.state.Task.Lifecycle = task.Completed }},
		"other-turn":     {task.ErrState, func(_ *handoffFixture, r *fixtureRoute, _ *task.Intent) { r.state.Task.Reference.TurnID = "other" }},
		"other-dispatch": {task.ErrState, func(_ *handoffFixture, r *fixtureRoute, _ *task.Intent) { r.state.Task.DispatchID = "other" }},
		"still-active": {task.ErrState, func(_ *handoffFixture, r *fixtureRoute, _ *task.Intent) {
			r.state.Task.Admission.State = task.AdmissionActive
		}},
		"unsendable": {broken, func(_ *handoffFixture, r *fixtureRoute, _ *task.Intent) { r.errs["sendable"] = broken }},
	} {
		t.Run(name, func(t *testing.T) {
			f := newHandoffFixture(t)
			if err := f.boundary(t, task.Cancel, func(r *fixtureRoute, i *task.Intent) { c.change(f, r, i) }); err != c.want {
				t.Fatal(err, "want", c.want)
			}
		})
	}
}

func TestClaimHoldsAnOperationForOneCall(t *testing.T) {
	f := newHandoffFixture(t)
	release := f.claim(t, "operation")
	if again, err := f.handoff.Claim("operation", func(context.Context) error { return nil }); again != nil || err != capability.ErrHandoffHeld {
		t.Fatal("claimed twice", err)
	}
	f.claim(t, "other")()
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

func TestDispatchNeedsItsClaimGrantAndLifetime(t *testing.T) {
	for name, change := range map[string]func(*handoffFixture, *capability.HandoffScope){
		"control": func(_ *handoffFixture, in *capability.HandoffScope) { in.Grant.Control = false },
		"origin":  func(_ *handoffFixture, in *capability.HandoffScope) { in.Grant.Origin.BackendGeneration = "other" },
		"owner":   func(_ *handoffFixture, in *capability.HandoffScope) { in.Turn.OwnerID = "other" },
		"grant":   func(_ *handoffFixture, in *capability.HandoffScope) { in.Grant = nil },
		"journal": func(f *handoffFixture, _ *capability.HandoffScope) { f.unreadable = true },
	} {
		f := newHandoffFixture(t)
		scope := f.scope("task")
		change(f, &scope)
		if _, err := f.run(t, scope, task.Create); err == nil || len(f.opened) != 0 || len(f.built) != 0 {
			t.Fatal(name, "reached a client", err)
		}
	}
	f := newHandoffFixture(t)
	if _, err := f.handoff.Dispatch(context.Background(), f.scope("task"), capability.HandoffEffect{Action: task.Create, OperationID: "operation", TaskID: "task"}); err != task.ErrUnavailable || len(f.opened) != 0 {
		t.Fatal("dispatched without a claim", err)
	}
}

func TestDispatchKeepsTheClientOfATaskUntilTheGrantIsRenewed(t *testing.T) {
	f := newHandoffFixture(t)
	scope := f.scope("task")
	for range 2 {
		if _, err := f.run(t, scope, task.Create); err != nil {
			t.Fatal(err)
		}
	}
	if len(f.opened) != 1 || f.owners != 1 {
		t.Fatal("a second client or owner for one task", len(f.opened), f.owners)
	}
	// The same project and policy under a new approval: a new client, one owner.
	scope.Grant.Selection = fixtureSelection{binding: fixtureBinding(), socket: "renewed"}
	if _, err := f.run(t, scope, task.Message); err != nil {
		t.Fatal(err)
	}
	if len(f.opened) != 2 || f.opened[0].closes != 1 || f.opened[1].closes != 0 || f.owners != 1 || f.built[2] != clientport.ProfileClient(f.opened[1]) {
		t.Fatal("renewal did not replace the client", len(f.opened))
	}
	foreign := fixtureBinding()
	foreign.ConfigDigest = strings.Repeat("b", 64)
	scope.Grant.Selection = fixtureSelection{binding: foreign}
	if _, err := f.run(t, scope, task.Message); err != task.ErrIdentity || len(f.opened) != 2 {
		t.Fatal("another binding took the task", err)
	}
	// One task at a time is active, so the next one retires the client before it.
	if _, err := f.run(t, f.scope("next"), task.Create); err != nil || f.opened[1].closes != 1 || len(f.retained(t).Clients) != 1 {
		t.Fatal("an idle client stayed", err)
	}
}

func TestAClientThatDoesNotCloseHoldsBackNoEffect(t *testing.T) {
	for _, next := range []string{"task", "another"} {
		f := newHandoffFixture(t)
		if _, err := f.run(t, f.scope("task"), task.Create); err != nil {
			t.Fatal(err)
		}
		f.opened[0].err = errors.New("does not close")
		scope := f.scope(next)
		scope.Grant.Selection = fixtureSelection{binding: fixtureBinding(), socket: "renewed"}
		if _, err := f.run(t, scope, task.Continue); err != nil || len(f.opened) != 2 || f.built[1] != clientport.ProfileClient(f.opened[1]) {
			t.Fatal(next, "is held back", err)
		}
		if _, kept := f.retained(t).Clients[f.opened[0]]; !kept {
			t.Fatal("Close would not hear of the client")
		}
	}
}

// The turn reports events after its effect has ended. They ask the grant, and
// nobody who is gone.
func TestTheAuthorityOfATurnOutlivesTheCallThatStartedIt(t *testing.T) {
	f := newHandoffFixture(t)
	var given peer.Authority
	handoff, err := NewHandoff(f.service, func(_ repo.SelectedJournal, _ clientport.ProfileClient, authority peer.Authority, _ bool) (capability.HandoffTurn, error) {
		given = authority
		return handoffTurn{f: f}, nil
	})
	if err != nil {
		t.Fatal(err)
	}
	f.handoff = handoff
	f.apply = func(ctx context.Context, _ capability.HandoffEffect) (task.Receipt, error) {
		f.caller = task.ErrState
		if err := given.Recheck(ctx, fixtureBinding()); err != task.ErrState {
			t.Error("the caller of a running effect is not asked", err)
		}
		return task.Receipt{State: task.Known}, nil
	}
	if _, err := f.run(t, f.scope("task"), task.Create); err != nil {
		t.Fatal(err)
	}
	if err := given.Recheck(context.Background(), fixtureBinding()); err != nil {
		t.Fatal("an ended effect still asks its caller", err)
	}
	if err := given.RecheckParent(context.Background(), task.Parent{}); err != task.ErrUnavailable {
		t.Fatal("the write boundary takes an ended effect", err)
	}
	f.authority.recheck = task.ErrIdentity
	if err := given.Recheck(context.Background(), fixtureBinding()); err != task.ErrIdentity {
		t.Fatal("a withdrawn grant holds", err)
	}
}

// Its client takes no further effect, and nothing about the task needs it. That no
// other effect is sent meanwhile is held by the journal, which Dispatch asks.
func TestAnUnknownOutcomeCostsTheClient(t *testing.T) {
	for name, uncertain := range map[string]func(*handoffFixture){
		"pending":    func(f *handoffFixture) { f.found = &repo.Operation{} },
		"unreadable": func(f *handoffFixture) { f.lookupErr = task.ErrUnknown },
	} {
		t.Run(name, func(t *testing.T) {
			f := newHandoffFixture(t)
			uncertain(f)
			applied := 0
			f.apply = func(context.Context, capability.HandoffEffect) (task.Receipt, error) {
				applied++
				return task.Receipt{State: task.Uncertain}, nil
			}
			receipt, err := f.run(t, f.scope("task"), task.Cancel)
			if name == "pending" && (err != nil || receipt.State != task.Uncertain) || name == "unreadable" && err != task.ErrUnknown {
				t.Fatal("outcome changed", receipt, err)
			}
			if applied != 1 || len(f.opened) != 1 || f.opened[0].closes != 1 {
				t.Fatal("sent again, or the client stayed", applied, len(f.opened))
			}
			if got := f.retained(t); got.Tasks != 1 || len(got.Clients) != 0 {
				t.Fatal("the owner of the task was dropped", got)
			}
		})
	}
}

// A turn must be stoppable when the client that runs it is lost. Only a stop that
// the journal has not stored is tried again, and only once.
func TestAStopNeedsNoClientThatWorkedBefore(t *testing.T) {
	for _, c := range []struct {
		action  task.Action
		repairs bool
		clients int
	}{{task.Cancel, true, 2}, {task.Cancel, false, 2}, {task.Message, true, 1}} {
		f := newHandoffFixture(t)
		if _, err := f.run(t, f.scope("task"), task.Create); err != nil {
			t.Fatal(err)
		}
		applied := 0
		f.apply = func(context.Context, capability.HandoffEffect) (task.Receipt, error) {
			if applied++; applied == 2 && c.repairs {
				return task.Receipt{State: task.Known}, nil
			}
			return task.Receipt{}, task.ErrUnknown
		}
		_, err := f.run(t, f.scope("task"), c.action)
		if (err == nil) != (c.clients == 2 && c.repairs) || applied != c.clients || len(f.opened) != c.clients || f.opened[0].closes != 1 {
			t.Fatal(c, err, applied, len(f.opened))
		}
	}
	// The first client of a task is fresh already.
	f := newHandoffFixture(t)
	f.apply = func(context.Context, capability.HandoffEffect) (task.Receipt, error) {
		return task.Receipt{}, task.ErrUnknown
	}
	if _, err := f.run(t, f.scope("task"), task.Cancel); err != task.ErrUnavailable || len(f.opened) != 1 {
		t.Fatal(err, len(f.opened))
	}
}

// A failure with nothing in the journal is a refusal, whatever the client called
// it, and the client that failed is not asked again.
func TestDispatchForgetsAnEffectThatNeverReachedTheJournal(t *testing.T) {
	f := newHandoffFixture(t)
	f.apply = func(context.Context, capability.HandoffEffect) (task.Receipt, error) {
		return task.Receipt{}, task.ErrUnknown
	}
	for n := range 3 {
		if _, err := f.run(t, f.scope("task"), task.Create); err != task.ErrUnavailable {
			t.Fatal(err)
		}
		if got := f.retained(t); got.Tasks != 0 || got.Routes != 0 || len(got.Clients) != 0 || f.opened[n].closes != 1 {
			t.Fatal("a refused create was retained", got)
		}
	}
	f.apply = func(context.Context, capability.HandoffEffect) (task.Receipt, error) {
		return task.Receipt{}, task.ErrUnsupported
	}
	if _, err := f.run(t, f.scope("task"), task.Message); err != task.ErrUnsupported {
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
	f.apply = func(context.Context, capability.HandoffEffect) (task.Receipt, error) {
		return task.Receipt{}, task.ErrState
	}
	scope := f.scope("task")
	scope.Turn.TaskEpoch = 2
	used := map[uint64]bool{}
	for range 3 {
		if _, err := f.run(t, scope, task.Continue); err != task.ErrState {
			t.Fatal(err)
		}
		epoch := f.routes[len(f.routes)-1].scope.TaskEpoch
		if got := f.retained(t); got.Tasks != 1 || got.Routes != 1 || used[epoch] || epoch < 2 {
			t.Fatal("a refused continue was retained, or its epoch used twice", got, epoch)
		}
		used[epoch] = true
	}
	// A control has the route of its turn, which may be read right now.
	if _, err := f.run(t, f.scope("task"), task.Message); err != task.ErrState || f.retained(t).Routes != 1 {
		t.Fatal("a refused message took the route of the turn", err)
	}
}

// Farol let nothing be sent, and the client that was refused sends no more.
func TestAnEffectThatWasNotSentCostsItsClient(t *testing.T) {
	f := newHandoffFixture(t)
	receipt := task.Receipt{State: task.Rejected, Code: task.NotSent}
	f.found = &repo.Operation{Receipt: receipt, Settled: true}
	f.apply = func(context.Context, capability.HandoffEffect) (task.Receipt, error) { return receipt, nil }
	if got, err := f.run(t, f.scope("task"), task.Create); err != nil || got != receipt || f.opened[0].closes != 1 || f.retained(t).Tasks != 1 {
		t.Fatal(got, err)
	}
}

// What refused a stop may be held by the client, which would refuse every press. A
// message that was refused leaves the client of the running turn alone.
func TestAStopThatWasRefusedCostsItsClient(t *testing.T) {
	for action, closes := range map[task.Action]int{task.Cancel: 1, task.Message: 0} {
		f := newHandoffFixture(t)
		receipt := task.Receipt{State: task.Rejected, Code: "CODEX_OPERATION_CAPACITY"}
		f.found = &repo.Operation{Receipt: receipt, Settled: true}
		applied := 0
		f.apply = func(context.Context, capability.HandoffEffect) (task.Receipt, error) { applied++; return receipt, nil }
		if got, err := f.run(t, f.scope("task"), action); err != nil || got != receipt || applied != 1 || f.opened[0].closes != closes {
			t.Fatal(action, got, err, applied, f.opened[0].closes)
		}
		if _, err := f.run(t, f.scope("task"), action); err != nil || len(f.opened) != 1+closes {
			t.Fatal(action, "the next press met the same client", err, len(f.opened))
		}
	}
}

// A client was told that the turn ended, and the journal was not. Codex may list the
// turn as running all the same: no press sends a stop for it, over that client or a
// later one. The end of another turn holds no stop back.
func TestAStopIsNotAskedForATurnWhoseEndAClientWasTold(t *testing.T) {
	turn := task.Reference{ThreadID: "thread", TurnID: "turn"}
	for name, c := range map[string]struct {
		told    task.Reference
		renewed bool
		refused bool
	}{
		"the client is there":  {told: turn, refused: true},
		"the grant is renewed": {told: turn, renewed: true, refused: true},
		"another turn ended":   {told: task.Reference{ThreadID: "thread", TurnID: "before"}},
	} {
		t.Run(name, func(t *testing.T) {
			f := newHandoffFixture(t)
			scope := f.scope("task")
			if _, err := f.run(t, scope, task.Create); err != nil {
				t.Fatal(err)
			}
			applied := 0
			f.apply = func(context.Context, capability.HandoffEffect) (task.Receipt, error) {
				applied++
				return task.Receipt{State: task.Known}, nil
			}
			f.opened[0].ended = c.told
			if c.renewed {
				scope.Grant.Selection = fixtureSelection{binding: fixtureBinding(), socket: "renewed"}
			}
			for range 2 {
				_, err := f.stop(t, scope, turn)
				if c.refused && (err != task.ErrState || applied != 0) || !c.refused && (err != nil || applied == 0) {
					t.Fatal(err, applied)
				}
			}
		})
	}
}

// The end is told while a stop is refused, and that refusal costs the client.
func TestAClientGivenUpLeavesTheEndItWasTold(t *testing.T) {
	f := newHandoffFixture(t)
	scope, turn, applied := f.scope("task"), task.Reference{ThreadID: "thread", TurnID: "turn"}, 0
	receipt := task.Receipt{State: task.Rejected, Code: "CODEX_ACTIVE_TURN_REQUIRED"}
	f.apply = func(context.Context, capability.HandoffEffect) (task.Receipt, error) {
		applied++
		f.opened[0].ended, f.found = turn, &repo.Operation{Receipt: receipt, Settled: true}
		return receipt, nil
	}
	if got, err := f.stop(t, scope, turn); err != nil || got != receipt || f.opened[0].closes != 1 {
		t.Fatal(got, err, f.opened[0].closes)
	}
	f.found = nil
	if _, err := f.stop(t, scope, turn); err != task.ErrState || applied != 1 {
		t.Fatal("a stop of a turn known to have ended was asked", err, applied)
	}
}

// The time of an effect ran out before its intent was stored.
func TestAnEffectThatIsTooLateToBeStoredIsNotUnknown(t *testing.T) {
	for _, late := range []error{context.DeadlineExceeded, context.Canceled} {
		f := newHandoffFixture(t)
		f.apply = func(context.Context, capability.HandoffEffect) (task.Receipt, error) { return task.Receipt{}, late }
		if _, err := f.run(t, f.scope("task"), task.Create); err != task.ErrUnavailable {
			t.Fatal(err)
		}
	}
}

func TestDispatchOutlivesTheCallThatAsked(t *testing.T) {
	f := newHandoffFixture(t)
	ctx, cancel := context.WithCancel(context.Background())
	f.apply = func(ctx context.Context, _ capability.HandoffEffect) (task.Receipt, error) {
		cancel()
		return task.Receipt{State: task.Known}, ctx.Err()
	}
	defer f.claim(t, "operation")()
	if _, err := f.handoff.Dispatch(ctx, f.scope("task"), capability.HandoffEffect{Action: task.Create, OperationID: "operation", TaskID: "task"}); err != nil {
		t.Fatal("the end of the call reached the effect", err)
	}
}

func TestReadSharesOneClientThatCannotDispatchAndReplacesALostOne(t *testing.T) {
	f := newHandoffFixture(t)
	read := func(id string, answer error) {
		t.Helper()
		err := f.handoff.Read(context.Background(), f.scope(id), func(context.Context, capability.HandoffTurn, repo.SelectedJournal) error { return answer })
		if err != answer {
			t.Fatal(err)
		}
	}
	read("task", nil)
	read("other", nil)
	read("task", task.ErrConflict)
	if len(f.opened) != 1 || f.effects[0] || f.owners != 2 {
		t.Fatal("reads did not share one observing client", len(f.opened), f.owners)
	}
	if err := f.dispatch(context.Background(), task.Intent{TaskID: "task"}); err != task.ErrUnsupported {
		t.Fatal("the observing client may dispatch", err)
	}
	// The shared client may be the reason, so a new one is asked. Its word holds.
	read("task", task.ErrUnknown)
	if len(f.opened) != 2 || f.opened[0].closes != 1 || f.opened[1].closes != 1 || len(f.retained(t).Clients) != 0 {
		t.Fatal("a lost client stayed, or was asked for good", len(f.opened))
	}
	read("task", task.ErrUnknown)
	if len(f.opened) != 3 {
		t.Fatal("a new client was not believed", len(f.opened))
	}
	read("task", nil)
	if len(f.opened) != 4 || f.opened[3].closes != 0 {
		t.Fatal("the next read opened no client", len(f.opened))
	}
	tries := 0
	if err := f.handoff.Read(context.Background(), f.scope("task"), func(context.Context, capability.HandoffTurn, repo.SelectedJournal) error {
		if tries++; tries == 1 {
			return task.ErrUnknown
		}
		return nil
	}); err != nil || tries != 2 || len(f.opened) != 5 || f.opened[3].closes != 1 || f.opened[4].closes != 0 {
		t.Fatal("a read over a lost client was not repaired", err, tries, len(f.opened))
	}
	ctx, cancel := context.WithCancel(context.Background())
	if err := f.handoff.Read(ctx, f.scope("task"), func(ctx context.Context, _ capability.HandoffTurn, _ repo.SelectedJournal) error {
		cancel()
		if ctx.Err() == nil {
			t.Error("a read outlives its call")
		}
		return task.ErrUnknown
	}); err != task.ErrUnknown || len(f.opened) != 5 || f.opened[4].closes != 1 {
		t.Fatal("asked again for nobody, or the client stayed", err, len(f.opened))
	}
	read("task", nil)
	renewed := f.scope("task")
	renewed.Grant.Selection = fixtureSelection{binding: fixtureBinding(), socket: "renewed"}
	if err := f.handoff.Read(context.Background(), renewed, func(context.Context, capability.HandoffTurn, repo.SelectedJournal) error { return nil }); err != nil || len(f.opened) != 7 || f.opened[5].closes != 1 {
		t.Fatal("a renewed grant kept the old client", err)
	}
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

func TestCloseRetiresTheClientsOfAHandoff(t *testing.T) {
	f := newHandoffFixture(t)
	if _, err := f.run(t, f.scope("task"), task.Create); err != nil {
		t.Fatal(err)
	}
	if err := f.handoff.Read(context.Background(), f.scope("task"), func(context.Context, capability.HandoffTurn, repo.SelectedJournal) error { return nil }); err != nil {
		t.Fatal(err)
	}
	if _, err := f.service.Close(context.Background(), CloseCommand{}); err != nil {
		t.Fatal(err)
	}
	if len(f.opened) != 2 || f.opened[0].closes != 1 || f.opened[1].closes != 1 || f.routes[0].fenced.Load() != 1 {
		t.Fatal("close missed a client or a route")
	}
	if _, err := f.handoff.Hold(context.Background()); err != task.ErrUnavailable {
		t.Fatal("a closed lifetime lets a change in", err)
	}
	if handoff, err := NewHandoff(nil, nil); handoff != nil || err == nil {
		t.Fatal("handoff without a lifetime")
	}
}
