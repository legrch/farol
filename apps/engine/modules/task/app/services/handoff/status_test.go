package handoff

import (
	"context"
	"testing"
	"time"

	clientport "github.com/legrch/farol/apps/engine/modules/task/app/ports/client"
	"github.com/legrch/farol/apps/engine/modules/task/domain/task"
)

func (c *codexClient) Evidence(_ context.Context, _ task.Binding, at task.Reference) (clientport.TurnEvidence, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.asked = append(c.asked, at)
	if c.reading != nil {
		c.reading()
	}
	if c.reported == nil {
		return clientport.TurnEvidence{}, task.ErrUnknown
	}
	return *c.reported, nil
}

// What an ended turn reported is read only when asked, over a client of its own,
// and a turn that cannot be read still answers its status.
func TestStatusReadsWhatAnEndedTurnReportedOnlyWhenAsked(t *testing.T) {
	e := start(t)
	id := e.created("op")
	e.codex.reported = &clientport.TurnEvidence{CommandCount: 2}
	asking := StatusQuery{Caller: allowed, TaskID: id, IncludeEvidence: true}
	asked := func() *StatusResult {
		t.Helper()
		out, err := e.Status(context.Background(), asking)
		if err != nil {
			t.Fatal(err)
		}
		return out
	}
	if s := asked(); s.Evidence != nil || s.EvidenceState != EvidenceTurnNotSeenEnded || len(e.codex.asked) != 0 {
		t.Fatal("a running turn was read", s)
	}
	e.codex.end("op", task.Failed, "")
	if s := e.status(id); s.Row.Lifecycle != task.Failed || s.Evidence != nil || s.EvidenceState != "" || len(e.codex.asked) != 0 {
		t.Fatal("read without being asked", s)
	}
	before := len(e.clients)
	s := asked()
	if s.Evidence == nil || s.EvidenceState != EvidenceRead || s.Evidence.CommandCount != 2 || len(e.codex.asked) != 1 || e.codex.asked[0] != s.Reference {
		t.Fatal("not the ended turn's evidence", s, e.codex.asked)
	}
	if len(e.clients) != before+1 || !e.clients[before].closed.Load() {
		t.Fatal("the read had no client of its own, or kept it", len(e.clients)-before)
	}
	e.codex.reported = nil
	if s := asked(); s.Evidence != nil || s.EvidenceState != EvidenceUnreadable || s.Row.Lifecycle != task.Failed || !s.Capabilities.Continue {
		t.Fatal("an unread turn", s)
	}
	// What was read is told only under a grant that still holds.
	e.codex.reported = &clientport.TurnEvidence{CommandCount: 2}
	e.codex.reading = func() { e.recheck = task.ErrIdentity }
	if out, err := e.Status(context.Background(), asking); err == nil {
		t.Fatal("told after the grant was withdrawn", out)
	}
}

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

// A completed turn that left no text ended, and its result is not held as the one
// it gave. A turn that ended otherwise gave none.
func TestACompletedResultWithoutATextIsNotRetained(t *testing.T) {
	for end, retained := range map[task.Lifecycle]bool{task.Completed: false, task.Failed: true, task.Interrupted: true} {
		e := start(t)
		id := e.created("op")
		e.codex.end("op", end, "")
		e.status(id)
		out, err := e.Result(context.Background(), ResultQuery{Caller: allowed, TaskID: id, DispatchID: "op"})
		if err != nil || out.Lifecycle != end || out.Retained != retained || !out.Observed || out.Text != "" {
			t.Fatal(end, out, err)
		}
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
