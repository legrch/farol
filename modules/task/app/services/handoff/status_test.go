package handoff

import (
	"context"
	"testing"
	"time"

	"github.com/legrch/farol/modules/task/domain/task"
)

func TestStatusTellsWhatTheTaskCanDoNow(t *testing.T) {
	e := start(t)
	id := e.created("op")
	if s := e.status(id); s.Row.Lifecycle != task.Running || s.Capabilities != (task.Capabilities{Message: true, Cancel: true}) || !s.MayNeedApproval || !s.Reference.Complete(task.Codex) {
		t.Fatal(s)
	}
	e.grant.Control = false
	e.grant.ApprovalPolicy = "never"
	if s := e.status(id); s.Capabilities != (task.Capabilities{}) || s.MayNeedApproval {
		t.Fatal("control without the right to it", s)
	}
	e.grant.Control = true
	e.codex.end("op", task.Failed, "")
	if s := e.status(id); s.Row.Lifecycle != task.Failed || s.Capabilities != (task.Capabilities{Continue: true}) {
		t.Fatal(s)
	}
}

// What is stored is not told as seen now.
func TestARunningTurnThatIsNotObservedSaysSo(t *testing.T) {
	e := start(t)
	id := e.created("op")
	if s := e.status(id); !s.Observed {
		t.Fatal(s)
	}
	unseen := func(when string) {
		t.Helper()
		s := e.status(id)
		out, err := e.Result(context.Background(), ResultQuery{Caller: allowed, TaskID: id, DispatchID: "op"})
		if err != nil || s.Observed || out.Observed || s.Row.Lifecycle != task.Running || out.Lifecycle != task.Running {
			t.Fatal(when, s, out, err)
		}
	}
	e.codex.down = true
	unseen("Codex does not answer")
	e.codex.down = false
	if s := e.status(id); !s.Observed || !s.Capabilities.Message {
		t.Fatal("a failed observation cost the steering", s)
	}
	e.codex.end("op", task.Completed, "done")
	release, err := e.d.Lifetime.Hold(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	unseen("another call observes")
	release()
	if s := e.status(id); !s.Observed || s.Row.Lifecycle != task.Completed {
		t.Fatal(s)
	}
}

// The turn goes on after its create has answered, and so does what it reports.
// A read of Codex ends with its call and lets the next one in. What it saw is
// stored all the same.
func TestAnObservationEndsWithItsCall(t *testing.T) {
	e := start(t)
	id := e.created("op")
	e.codex.hang = make(chan struct{})
	ctx, cancel := context.WithCancel(context.Background())
	ended := make(chan error, 1)
	go func() {
		_, err := e.Status(ctx, StatusQuery{Caller: allowed, TaskID: id})
		ended <- err
	}()
	<-e.codex.hang
	cancel()
	select {
	case <-ended:
	case <-time.After(10 * time.Second):
		t.Fatal("the read outlives its call")
	}
	e.codex.hang = nil
	if s := e.status(id); !s.Observed || s.Row.Lifecycle != task.Running {
		t.Fatal("the next call is held back", s)
	}
	ctx, cancel = context.WithCancel(context.Background())
	e.codex.end("op", task.Completed, "done")
	e.codex.seen = cancel
	_, _ = e.Status(ctx, StatusQuery{Caller: allowed, TaskID: id})
	e.codex.seen, e.codex.down = nil, true
	if s := e.status(id); s.Row.Lifecycle != task.Completed || !s.Capabilities.Continue {
		t.Fatal("what was seen is lost", s)
	}
	if out, err := e.Continue(context.Background(), ContinueCommand(following(id, "op", "next"))); err != nil || out.Receipt.State != task.Known {
		t.Fatal("a call that went cost the journal", out, err)
	}
}

func TestTheEventsOfARunningTurnDoNotCostItsControl(t *testing.T) {
	e := start(t)
	id := e.created("op")
	op, err := e.store.Lookup(context.Background(), "op")
	if err != nil || len(op.Events.Events) != 1 {
		t.Fatal("the event is not stored", op, err)
	}
	if s := e.status(id); !s.Capabilities.Message || e.clients[0].closed.Load() {
		t.Fatal("an event ended the control of its turn", s)
	}
}

func TestResultAndOperationComeFromTheJournal(t *testing.T) {
	e := start(t)
	id := e.created("op")
	result := func() (*ResultResult, error) {
		return e.Result(context.Background(), ResultQuery{Caller: allowed, TaskID: id, DispatchID: "op"})
	}
	if out, err := result(); err != nil || out.Retained || out.Lifecycle != task.Running {
		t.Fatal(out, err)
	}
	e.codex.end("op", task.Completed, "done")
	e.status(id)
	e.codex.down = true // An ended turn needs no provider.
	if out, err := result(); err != nil || !out.Retained || out.Text != "done" {
		t.Fatal(out, err)
	}
	if out, err := e.Operation(context.Background(), OperationQuery{Caller: allowed, OperationID: "op"}); err != nil || !out.Accepted || out.TaskID != id || out.Action != task.Create || out.Receipt.State != task.Known {
		t.Fatal(out, err)
	}
	// The grant or the caller went while the answer was read.
	e.recheck = task.ErrState
	if out, err := result(); err == nil {
		t.Fatal("disclosed after the grant went", out)
	}
	e.recheck = nil
	asked := 0
	caller := func(context.Context) error {
		if asked++; asked > 1 {
			return task.ErrState
		}
		return nil
	}
	if out, err := e.Result(context.Background(), ResultQuery{Caller: caller, TaskID: id, DispatchID: "op"}); err == nil {
		t.Fatal("disclosed after the caller went", out)
	}
}
