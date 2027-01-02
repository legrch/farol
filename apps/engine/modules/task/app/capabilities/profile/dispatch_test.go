package profile

import (
	"context"
	"strings"
	"testing"

	capabilityport "github.com/legrch/farol/apps/engine/modules/task/app/ports/capability"
	clientport "github.com/legrch/farol/apps/engine/modules/task/app/ports/client"
	repoport "github.com/legrch/farol/apps/engine/modules/task/app/ports/repo"
	"github.com/legrch/farol/apps/engine/modules/task/domain"
	"github.com/legrch/farol/apps/engine/modules/task/domain/task"
)

func TestDispatchNeedsItsClaimGrantAndLifetime(t *testing.T) {
	for name, change := range map[string]func(*handoffFixture, *capabilityport.HandoffScope){
		"control": func(_ *handoffFixture, in *capabilityport.HandoffScope) { in.Grant.Control = false },
		"origin":  func(_ *handoffFixture, in *capabilityport.HandoffScope) { in.Grant.Origin.BackendGeneration = "other" },
		"owner":   func(_ *handoffFixture, in *capabilityport.HandoffScope) { in.Turn.OwnerID = "other" },
		"grant":   func(_ *handoffFixture, in *capabilityport.HandoffScope) { in.Grant = nil },
		"journal": func(f *handoffFixture, _ *capabilityport.HandoffScope) { f.unreadable = true },
	} {
		f := newHandoffFixture(t)
		scope := f.scope("task")
		change(f, &scope)
		if _, err := f.run(t, scope, task.Create); err == nil || len(f.opened) != 0 || len(f.built) != 0 {
			t.Fatal(name, "reached a client", err)
		}
	}
	f := newHandoffFixture(t)
	if _, err := f.profile.Dispatch(context.Background(), capabilityport.DispatchParams{
		Scope: f.scope("task"),
		Effect: capabilityport.HandoffEffect{
			Action:      task.Create,
			OperationID: "operation",
			TaskID:      "task",
		},
	}); err != domain.ErrUnavailable || len(f.opened) != 0 {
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
	scope.Grant.Selection = fixtureSelection{
		binding: fixtureBinding(),
		socket:  "renewed",
	}
	if _, err := f.run(t, scope, task.Message); err != nil {
		t.Fatal(err)
	}
	if len(f.opened) != 2 || f.opened[0].closes != 1 || f.opened[1].closes != 0 || f.owners != 1 || f.built[2] != clientport.ProfileClient(f.opened[1]) {
		t.Fatal("renewal did not replace the client", len(f.opened))
	}
	foreign := fixtureBinding()
	foreign.ConfigDigest = strings.Repeat("b", 64)
	scope.Grant.Selection = fixtureSelection{binding: foreign}
	if _, err := f.run(t, scope, task.Message); err != domain.ErrIdentity || len(f.opened) != 2 {
		t.Fatal("another binding took the task", err)
	}
	// One task at a time is active, so the next one retires the client before it.
	if _, err := f.run(t, f.scope("next"), task.Create); err != nil || f.opened[1].closes != 1 || len(f.retained(t).Clients) != 1 {
		t.Fatal("an idle client stayed", err)
	}
}

// Its client takes no further effect, and nothing about the task needs it. That no
// other effect is sent meanwhile is held by the journal, which Dispatch asks.
func TestAnUnknownOutcomeCostsTheClient(t *testing.T) {
	for name, uncertain := range map[string]func(*handoffFixture){
		"pending":    func(f *handoffFixture) { f.found = &repoport.OperationRecord{} },
		"unreadable": func(f *handoffFixture) { f.lookupErr = domain.ErrUnknown },
	} {
		t.Run(name, func(t *testing.T) {
			f := newHandoffFixture(t)
			uncertain(f)
			applied := 0
			f.apply = func(context.Context, capabilityport.HandoffEffect) (task.Receipt, error) {
				applied++
				return task.Receipt{State: task.Uncertain}, nil
			}
			receipt, err := f.run(t, f.scope("task"), task.Cancel)
			if name == "pending" && (err != nil || receipt.State != task.Uncertain) || name == "unreadable" && err != domain.ErrUnknown {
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
		f.apply = func(context.Context, capabilityport.HandoffEffect) (task.Receipt, error) {
			if applied++; applied == 2 && c.repairs {
				return task.Receipt{State: task.Known}, nil
			}
			return task.Receipt{}, domain.ErrUnknown
		}
		_, err := f.run(t, f.scope("task"), c.action)
		if (err == nil) != (c.clients == 2 && c.repairs) || applied != c.clients || len(f.opened) != c.clients || f.opened[0].closes != 1 {
			t.Fatal(c, err, applied, len(f.opened))
		}
	}
	// The first client of a task is fresh already.
	f := newHandoffFixture(t)
	f.apply = func(context.Context, capabilityport.HandoffEffect) (task.Receipt, error) {
		return task.Receipt{}, domain.ErrUnknown
	}
	if _, err := f.run(t, f.scope("task"), task.Cancel); err != domain.ErrUnavailable || len(f.opened) != 1 {
		t.Fatal(err, len(f.opened))
	}
}

// Farol let nothing be sent, and the client that was refused sends no more.
func TestAnEffectThatWasNotSentCostsItsClient(t *testing.T) {
	f := newHandoffFixture(t)
	receipt := task.Receipt{
		State: task.Rejected,
		Code:  task.NotSent,
	}
	f.found = &repoport.OperationRecord{
		Receipt: receipt,
		Settled: true,
	}
	f.apply = func(context.Context, capabilityport.HandoffEffect) (task.Receipt, error) { return receipt, nil }
	if got, err := f.run(t, f.scope("task"), task.Create); err != nil || got != receipt || f.opened[0].closes != 1 || f.retained(t).Tasks != 1 {
		t.Fatal(got, err)
	}
}

// What refused a stop may be held by the client, which would refuse every press. A
// message that was refused leaves the client of the running turn alone.
func TestAStopThatWasRefusedCostsItsClient(t *testing.T) {
	for action, closes := range map[task.Action]int{
		task.Cancel:  1,
		task.Message: 0,
	} {
		f := newHandoffFixture(t)
		receipt := task.Receipt{
			State: task.Rejected,
			Code:  "CODEX_OPERATION_CAPACITY",
		}
		f.found = &repoport.OperationRecord{
			Receipt: receipt,
			Settled: true,
		}
		applied := 0
		f.apply = func(context.Context, capabilityport.HandoffEffect) (task.Receipt, error) {
			applied++
			return receipt, nil
		}
		if got, err := f.run(t, f.scope("task"), action); err != nil || got != receipt || applied != 1 || f.opened[0].closes != closes {
			t.Fatal(action, got, err, applied, f.opened[0].closes)
		}
		if _, err := f.run(t, f.scope("task"), action); err != nil || len(f.opened) != 1+closes {
			t.Fatal(action, "the next press met the same client", err, len(f.opened))
		}
	}
}

// The time of an effect ran out before its intent was stored.
func TestAnEffectThatIsTooLateToBeStoredIsNotUnknown(t *testing.T) {
	for _, late := range []error{context.DeadlineExceeded, context.Canceled} {
		f := newHandoffFixture(t)
		f.apply = func(context.Context, capabilityport.HandoffEffect) (task.Receipt, error) { return task.Receipt{}, late }
		if _, err := f.run(t, f.scope("task"), task.Create); err != domain.ErrUnavailable {
			t.Fatal(err)
		}
	}
}

func TestDispatchOutlivesTheCallThatAsked(t *testing.T) {
	f := newHandoffFixture(t)
	ctx, cancel := context.WithCancel(context.Background())
	f.apply = func(ctx context.Context, _ capabilityport.HandoffEffect) (task.Receipt, error) {
		cancel()
		return task.Receipt{State: task.Known}, ctx.Err()
	}
	defer f.claim(t, "operation")()
	if _, err := f.profile.Dispatch(ctx, capabilityport.DispatchParams{
		Scope: f.scope("task"),
		Effect: capabilityport.HandoffEffect{
			Action:      task.Create,
			OperationID: "operation",
			TaskID:      "task",
		},
	}); err != nil {
		t.Fatal("the end of the call reached the effect", err)
	}
}
