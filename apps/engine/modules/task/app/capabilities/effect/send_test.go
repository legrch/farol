package effect_test

import (
	"context"
	"errors"
	"testing"
	"time"

	budgetcap "github.com/legrch/farol/apps/engine/modules/task/app/capabilities/budget"
	capabilityport "github.com/legrch/farol/apps/engine/modules/task/app/ports/capability"
	"github.com/legrch/farol/apps/engine/modules/task/domain"
	"github.com/legrch/farol/apps/engine/modules/task/domain/publication"
	"github.com/legrch/farol/apps/engine/modules/task/domain/task"
	"github.com/legrch/farol/tests/support/handofffixture"
)

// The caller goes for good while Codex starts the turn. It is told nothing, but the
// start is stored as known, so the next caller steers the turn.
func TestAStartWhoseCallerGoesOnceItWasSentStaysKnown(t *testing.T) {
	for _, action := range []task.Action{task.Create, task.Continue} {
		e, gone := start(t), false
		id := e.TaskID("op")
		if action == task.Continue {
			id = e.Created("before")
			e.Codex.End("before", task.Completed, "")
		}
		e.Codex.Began = func() { gone = true }
		caller := func(context.Context) error {
			if gone {
				return domain.ErrUnavailable
			}
			return nil
		}
		var err error
		if action == task.Create {
			command := creating("op")
			_, err = e.call(caller).Create(context.Background(), command)
		} else {
			command := following(id, "before", "op")
			_, err = e.call(caller).Continue(context.Background(), command)
		}
		if !gone || !errors.Is(err, domain.ErrUnknown) {
			t.Fatal(action, "told", err)
		}
		if op, err := e.Store.FindOperation(context.Background(), "op"); err != nil || op == nil || op.Receipt.State != task.Known || op.Receipt.Reference.TurnID == "" {
			t.Fatal(action, "stored", op, err)
		}
		if out, err := e.call(handofffixture.Allowed).Message(context.Background(), following(id, "op", "steer")); err != nil || out.Receipt.State != task.Known {
			t.Fatal(action, "the turn takes no message", out, err)
		}
	}
}

// occupied is a lifetime another call never leaves.
type occupied struct {
	capabilityport.Profile
	entered chan struct{}
}

func (o occupied) Hold(ctx context.Context) (func(), error) {
	close(o.entered)
	<-ctx.Done()
	return nil, domain.ErrUnavailable
}

// The wait for the turnstile is part of the execution of the call, and no Stop
// leaves the call itself.
func TestAWaitForATurnEndsWithTheExecutionAndLeavesItsCall(t *testing.T) {
	over, waited, inside := make(chan struct{}), make(chan error, 1), make(chan struct{})
	ctx := budgetcap.Ending(t.Context(), over)
	e := start(t)
	e.Served.Profile = occupied{e.Served.Profile, inside}
	go func() {
		_, err := e.call(handofffixture.Allowed).Create(ctx, creating("op"))
		waited <- err
	}()
	<-inside
	select {
	case err := <-waited:
		t.Fatal("the wait ended by itself", err)
	case <-time.After(20 * time.Millisecond):
	}
	close(over)
	select {
	case err := <-waited:
		if err != domain.ErrUnavailable || ctx.Err() != nil {
			t.Fatal(err, ctx.Err())
		}
	case <-time.After(5 * time.Second):
		t.Fatal("the wait outlived the Stop")
	}
}

// storedInA is two tasks in two folders, A and B, and an operation "once" of the
// action stored on the task of A, which this run of the engine started. No saved
// route is left.
func storedInA(t *testing.T, action task.Action) (e *engine, w *handofffixture.Ways, inA, inB string) {
	t.Helper()
	made, inB, inA := handofffixture.Elsewhere(t)
	e = &engine{made}
	if action == task.Continue {
		e.Codex.End("second", task.Completed, "")
	}
	w = e.Ways()
	if receipt, err := e.change(action, inA, "second", "once"); err != nil || receipt.State != task.Known {
		t.Fatal(action, receipt, err)
	}
	return e, w, inA, inB
}

// The folders of A and B.
const (
	folderA = "/fixture/other"
	folderB = "/fixture/project"
)

// only lets the party read and execute in that folder alone.
func (e *engine) only(root string) {
	e.Project = func(_ context.Context, q publication.AgentProject) (bool, error) {
		if q.Root != root {
			return false, domain.ErrAgentWorkspace
		}
		return true, nil
	}
}

type retry struct {
	name   string
	action task.Action
	taskID string
	other  string
}

// retries of the stored operation: the same request and three others under its ID.
func retries(action task.Action, inA, inB string) []retry {
	another := task.Cancel
	if action == task.Cancel {
		another = task.Message
	}
	out := []retry{{name: "identical", action: action, taskID: inA}, {name: "another task", action: action, taskID: inB},
		{name: "another action", action: another, taskID: inA}}
	if action != task.Cancel {
		out = append(out, retry{
			name:   "another message",
			action: action,
			taskID: inA,
			other:  "something else",
		})
	}
	return out
}

func (e *engine) retried(by capabilityport.HandoffParty, r retry) (task.Receipt, error) {
	sent := handofffixture.Following(r.action, r.taskID, "second", "once")
	if r.other != "" {
		sent.Message = r.other
	}
	if r.action != task.Cancel {
		return e.Effects.Follow(context.Background(), capabilityport.FollowParams{
			Party:  by,
			Effect: sent,
		})
	}
	stopped, err := e.Effects.Stop(context.Background(), capabilityport.StopParams{
		Party:  by,
		Effect: handofffixture.Stopping(r.taskID, "second", "once"),
	})
	return stopped.Receipt, err
}

func TestAReplayIsToldOnlyToWhoMayReadTheFolderOfTheStoredOperation(t *testing.T) {
	for _, action := range actions {
		e, w, inA, inB := storedInA(t, action)
		e.only(folderB)
		looks, executed, sent := w.Looks(), w.Executed, e.Codex.Sent()
		for _, r := range retries(action, inA, inB) {
			if _, err := e.retried(e.connector(), r); !errors.Is(err, domain.ErrUnknown) {
				t.Fatal(action, r.name, err)
			}
			if w.Looks() != looks || w.Executed != executed || e.Codex.Sent() != sent {
				t.Fatal(action, r.name, "Codex was asked", w.Looks(), w.Executed, e.Codex.Sent())
			}
		}
	}
}

func TestAPartyThatStillCoversTheFolderKeepsItsReceiptAndItsConflict(t *testing.T) {
	for _, action := range actions {
		e, _, inA, inB := storedInA(t, action)
		e.only(folderA)
		sent := e.Codex.Sent()
		for _, r := range retries(action, inA, inB) {
			receipt, err := e.retried(e.connector(), r)
			if r.name == "identical" && (err != nil || receipt.State != task.Known) || r.name != "identical" && !errors.Is(err, domain.ErrConflict) {
				t.Fatal(action, r.name, receipt, err)
			}
		}
		if e.Codex.Sent() != sent {
			t.Fatal(action, "sent again")
		}
	}
}

func TestAConflictIsNotToldOnceTheAccessIsWithdrawn(t *testing.T) {
	for _, action := range actions {
		e, w, _, inB := storedInA(t, action)
		w.Stale = domain.ErrIdentity
		if _, err := e.retried(e.connector(), retry{
			action: action,
			taskID: inB,
		}); !errors.Is(err, domain.ErrUnknown) {
			t.Fatal(action, err)
		}
	}
}

func TestTheOwnersConflictPassesDisclosureToo(t *testing.T) {
	e := start(t)
	first := e.Created("op")
	way := &handofffixture.OwnerWay{E: e.Engine}
	by := capabilityport.HandoffParty{
		Caller:  handofffixture.Allowed,
		Project: e.Project,
		Grants:  ownerGrants{way, e.Grant.Selection.Binding()},
		OwnWay:  true,
	}
	stop := handofffixture.Stopping(first, "op", "once")
	if _, err := e.Effects.Stop(context.Background(), capabilityport.StopParams{
		Party:  by,
		Effect: stop,
	}); err != nil {
		t.Fatal(err)
	}
	stop.TaskID = "t-000000000000000000000000"
	if _, err := e.Effects.Stop(context.Background(), capabilityport.StopParams{
		Party:  by,
		Effect: stop,
	}); !errors.Is(err, domain.ErrConflict) {
		t.Fatal(err)
	}
	e.Recheck = domain.ErrIdentity
	if _, err := e.Effects.Stop(context.Background(), capabilityport.StopParams{
		Party:  by,
		Effect: stop,
	}); !errors.Is(err, domain.ErrUnknown) {
		t.Fatal(err)
	}
}

// ownerGrants is the owner's way for one binding.
type ownerGrants struct {
	way     *handofffixture.OwnerWay
	binding task.Binding
}

func (g ownerGrants) Current(ctx context.Context) (*capabilityport.HandoffGrant, error) {
	return g.way.Owner(ctx, g.binding)
}
