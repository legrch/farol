package profile

import (
	"context"
	"errors"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/legrch/farol/apps/engine/modules/task/app/ports/capability"
	clientport "github.com/legrch/farol/apps/engine/modules/task/app/ports/client"
	"github.com/legrch/farol/apps/engine/modules/task/app/ports/repo"
	"github.com/legrch/farol/apps/engine/modules/task/domain/task"
)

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
		if _, kept := f.service.clients[f.opened[0]]; !kept {
			t.Fatal("Close would not hear of the client")
		}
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

func TestHandoffOldClientCannotDispatchForNewRun(t *testing.T) {
	f := newHandoffFixture(t)
	if _, err := f.run(t, f.scope("prior"), task.Create); err != nil {
		t.Fatal(err)
	}
	old := f.dispatch
	if err := f.boundary(t, task.Message, func(_ *fixtureRoute, _ *task.Intent) { f.dispatch = old }); err != task.ErrIdentity {
		t.Fatal("previous task's client crossed the write boundary", err)
	}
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

// Stall the last caller read while another operation takes the lifetime gate.
// Neither a refusal nor an allowed write should need the gate to finish.
func TestDispatchFinishesWithTheProfileGateHeld(t *testing.T) {
	for _, cut := range []string{"caller", "journal", "allowed"} {
		t.Run(cut, func(t *testing.T) {
			f := newHandoffFixture(t)
			writes := 0
			err := f.boundary(t, task.Create, func(route *fixtureRoute, _ *task.Intent) {
				checking, resume := make(chan struct{}), make(chan struct{})
				checks := 0
				f.service.callers["operation"] = func(context.Context) error {
					checks++
					if checks == 2 {
						close(checking)
						<-resume
					}
					return f.caller
				}
				dispatch := f.dispatch
				f.dispatch = func(ctx context.Context, intent task.Intent) error {
					// Use a separate gate so the fixture can still log port calls.
					var gate sync.Mutex
					f.service.d.Gate = &gate
					done := make(chan error, 1)
					go func() { done <- dispatch(ctx, intent) }()
					select {
					case <-checking:
					case err := <-done:
						t.Fatalf("missed the final caller check: %v", err)
					}
					gate.Lock()
					switch cut {
					case "caller":
						f.caller = task.ErrUnavailable
					case "journal":
						route.errs["sendable"] = task.ErrUnavailable
					}
					close(resume)
					select {
					case err := <-done:
						gate.Unlock()
						if err == nil {
							writes++
						}
						return err
					case <-time.After(2 * time.Second):
						gate.Unlock()
						t.Error("dispatch waited on the profile gate after the caller check")
						return <-done
					}
				}
			})
			if cut == "allowed" {
				if err != nil || writes != 1 {
					t.Fatal(err, writes)
				}
			} else if err != task.ErrUnavailable || writes != 0 {
				t.Fatal(err, writes)
			}
		})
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

// The whole refusal table of the write boundary, for every action a handoff
// writes: what each one asks before it refuses, and that it asks nothing after.
func TestRecheckDispatchOfAParentlessTaskStopsAtTheFirstRefusal(t *testing.T) {
	broken := errors.New("broken")
	every := []task.Action{task.Create, task.Continue, task.Message, task.Cancel}
	controls, admitting := []task.Action{task.Message, task.Cancel}, []task.Action{task.Create, task.Continue, task.Message}
	// The order each action crosses the ports in, when nothing refuses.
	order := map[task.Action]string{
		task.Create:   "lookup recheck caller current caller sendable",
		task.Continue: "lookup recheck caller current caller sendable",
		task.Message:  "lookup read recheck caller current caller sendable",
		task.Cancel:   "lookup read recheck caller caller sendable",
	}
	type change = func(*handoffFixture, *fixtureRoute, *task.Intent)
	for _, c := range []struct {
		name    string
		actions []task.Action
		// until is the last port asked, and nth which of its calls that is.
		until  string
		nth    int
		want   error
		change change
	}{
		{"closed", every, "", 0, task.ErrUnavailable, func(f *handoffFixture, _ *fixtureRoute, _ *task.Intent) { f.closed.Store(true) }},
		{"binding", every, "", 0, task.ErrIdentity, func(_ *handoffFixture, _ *fixtureRoute, i *task.Intent) { i.Binding.Model = "other" }},
		{"parent-identity", every, "", 0, task.ErrIdentity, func(_ *handoffFixture, _ *fixtureRoute, i *task.Intent) {
			i.Parent = task.Parent{ThreadID: "a", TurnID: "b"}
		}},
		{"admission", every, "", 0, task.ErrIdentity, func(_ *handoffFixture, _ *fixtureRoute, i *task.Intent) { i.Admission.TaskID = "other" }},
		{"action", every, "", 0, task.ErrIdentity, func(_ *handoffFixture, _ *fixtureRoute, i *task.Intent) { i.Action = task.Resume }},
		{"scope", every, "", 0, task.ErrIdentity, func(_ *handoffFixture, _ *fixtureRoute, i *task.Intent) { i.Admission.TurnID = "other" }},
		{"operation", every, "", 0, task.ErrIdentity, func(_ *handoffFixture, _ *fixtureRoute, i *task.Intent) { i.OperationID = "other" }},
		{"lookup", every, "lookup", 1, broken, func(_ *handoffFixture, r *fixtureRoute, _ *task.Intent) { r.errs["lookup"] = broken }},
		{"absent", every, "lookup", 1, task.ErrUnknown, func(_ *handoffFixture, r *fixtureRoute, _ *task.Intent) { r.op = nil }},
		{"settled", every, "lookup", 1, task.ErrUnknown, func(_ *handoffFixture, r *fixtureRoute, _ *task.Intent) { r.op.Settled = true }},
		{"changed", every, "lookup", 1, task.ErrUnknown, func(_ *handoffFixture, _ *fixtureRoute, i *task.Intent) { i.Digest = "other" }},
		{"read", controls, "read", 1, broken, func(_ *handoffFixture, r *fixtureRoute, _ *task.Intent) { r.errs["read"] = broken }},
		{"no-state", controls, "read", 1, task.ErrState, func(_ *handoffFixture, r *fixtureRoute, _ *task.Intent) { r.state = nil }},
		{"pending", controls, "read", 1, task.ErrState, func(_ *handoffFixture, r *fixtureRoute, _ *task.Intent) { r.state.Pending = "other" }},
		{"completed", controls, "read", 1, task.ErrState, func(_ *handoffFixture, r *fixtureRoute, _ *task.Intent) { r.state.Task.Lifecycle = task.Completed }},
		{"cancelling", controls, "read", 1, task.ErrState, func(_ *handoffFixture, r *fixtureRoute, _ *task.Intent) { r.state.Task.CancelRequested = true }},
		{"reference", controls, "read", 1, task.ErrState, func(_ *handoffFixture, r *fixtureRoute, _ *task.Intent) { r.state.Task.Reference.TurnID = "other" }},
		{"admission-state", controls, "read", 1, task.ErrState, func(_ *handoffFixture, r *fixtureRoute, i *task.Intent) {
			r.state.Task.Admission.State = task.AdmissionRevoked
			if i.Action == task.Cancel {
				r.state.Task.Admission.State = task.AdmissionActive
			}
		}},
		{"other-dispatch", []task.Action{task.Cancel}, "read", 1, task.ErrState, func(_ *handoffFixture, r *fixtureRoute, _ *task.Intent) { r.state.Task.DispatchID = "other" }},
		{"authority", every, "recheck", 1, broken, func(f *handoffFixture, _ *fixtureRoute, _ *task.Intent) { f.authority.recheck = broken }},
		{"caller", every, "caller", 1, broken, func(f *handoffFixture, _ *fixtureRoute, _ *task.Intent) { f.caller = broken }},
		{"caller-missing", every, "recheck", 1, task.ErrUnavailable, func(f *handoffFixture, _ *fixtureRoute, _ *task.Intent) {
			delete(f.service.callers, "operation")
		}},
		{"route", admitting, "current", 1, broken, func(_ *handoffFixture, r *fixtureRoute, _ *task.Intent) { r.errs["current"] = broken }},
		{"superseded", admitting, "current", 1, task.ErrState, func(_ *handoffFixture, r *fixtureRoute, _ *task.Intent) { r.current.TaskEpoch++ }},
		{"withdrawn", admitting, "current", 1, task.ErrState, func(_ *handoffFixture, r *fixtureRoute, _ *task.Intent) { r.current = nil }},
		{"last-caller", every, "caller", 2, broken, func(f *handoffFixture, _ *fixtureRoute, _ *task.Intent) {
			asked := 0
			f.service.callers["operation"] = func(context.Context) error {
				f.log("caller")
				if asked++; asked == 2 {
					return broken
				}
				return nil
			}
		}},
		{"closed-last", every, "caller", 2, task.ErrUnavailable, func(f *handoffFixture, _ *fixtureRoute, _ *task.Intent) {
			asked := 0
			f.service.callers["operation"] = func(context.Context) error {
				f.log("caller")
				if asked++; asked == 2 {
					f.closed.Store(true)
				}
				return nil
			}
		}},
		{"route-unsendable", every, "sendable", 1, broken, func(_ *handoffFixture, r *fixtureRoute, _ *task.Intent) { r.errs["sendable"] = broken }},
	} {
		for _, action := range c.actions {
			t.Run(c.name+"/"+string(action), func(t *testing.T) {
				f := newHandoffFixture(t)
				err := f.boundary(t, action, func(r *fixtureRoute, i *task.Intent) { c.change(f, r, i) })
				if err != c.want {
					t.Fatal(err, "want", c.want)
				}
				var asked []string
				for left, calls := c.nth, strings.Fields(order[action]); left > 0 && len(calls) > 0; calls = calls[1:] {
					asked = append(asked, calls[0])
					if calls[0] == c.until {
						left--
					}
				}
				if got, want := strings.Join(f.calls, " "), strings.Join(asked, " "); got != want {
					t.Fatalf("order %q, want %q", got, want)
				}
			})
		}
	}
}

// The lifetime holds no more than maxTasks tasks and maxRoutes turns.
func TestHandoffHoldsRouteAndTaskBounds(t *testing.T) {
	f := newHandoffFixture(t)
	serve := func(id, turn string) error {
		scope := f.scope(id)
		scope.Turn.TurnID = turn
		f.gate.Lock()
		defer f.gate.Unlock()
		_, _, err := f.service.serve(scope)
		return err
	}
	for n := range maxTasks {
		if err := serve("task-"+strconv.Itoa(n), "turn"); err != nil {
			t.Fatal(err)
		}
	}
	if err := serve("beyond", "turn"); err != task.ErrUnavailable {
		t.Fatal("a task beyond the bound", err)
	}
	for n := maxTasks; n < maxRoutes; n++ {
		if err := serve("task-0", "turn-"+strconv.Itoa(n)); err != nil {
			t.Fatal(err)
		}
	}
	if err := serve("task-0", "overflow"); err != task.ErrUnavailable {
		t.Fatal("a turn beyond the bound", err)
	}
	if got := f.retained(t); got.Tasks != 1024 || got.Routes != 4096 {
		t.Fatal("bounds changed", got.Tasks, got.Routes)
	}
}
