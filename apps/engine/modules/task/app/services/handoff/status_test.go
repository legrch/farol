package handoff

import (
	"context"
	"testing"
	"time"

	"github.com/legrch/farol/apps/engine/modules/task/domain/task"
	"github.com/legrch/farol/tests/support/handofffixture"
)

// What an ended turn reported is read only when asked, over a client of its own,
// and a turn that cannot be read still answers its status.
func TestStatusReadsWhatAnEndedTurnReportedOnlyWhenAsked(t *testing.T) {
	e := start(t)
	id := e.created("op")
	e.Codex.Reported = &task.TurnEvidence{CommandCount: 2}
	asking := StatusQuery{TaskID: id, IncludeEvidence: true}
	asked := func() *StatusResult {
		t.Helper()
		out, err := e.call(handofffixture.Allowed).Status(context.Background(), asking)
		if err != nil {
			t.Fatal(err)
		}
		return out
	}
	if s := asked(); s.Evidence != nil || s.EvidenceState != evidenceTurnNotSeenEnded || len(e.Codex.Asked) != 0 {
		t.Fatal("a running turn was read", s)
	}
	e.Codex.End("op", task.Failed, "")
	if s := e.status(id); s.Row.Lifecycle != task.Failed || s.Evidence != nil || s.EvidenceState != "" || len(e.Codex.Asked) != 0 {
		t.Fatal("read without being asked", s)
	}
	before := len(e.Clients)
	s := asked()
	if s.Evidence == nil || s.EvidenceState != evidenceRead || s.Evidence.CommandCount != 2 || len(e.Codex.Asked) != 1 || e.Codex.Asked[0] != s.Reference {
		t.Fatal("not the ended turn's evidence", s, e.Codex.Asked)
	}
	if len(e.Clients) != before+1 || !e.Clients[before].Closed.Load() {
		t.Fatal("the read had no client of its own, or kept it", len(e.Clients)-before)
	}
	e.Codex.Reported = nil
	if s := asked(); s.Evidence != nil || s.EvidenceState != evidenceUnreadable || s.Row.Lifecycle != task.Failed || !s.Capabilities.Continue {
		t.Fatal("an unread turn", s)
	}
	// What was read is told only under a grant that still holds.
	e.Codex.Reported = &task.TurnEvidence{CommandCount: 2}
	e.Codex.Reading = func() { e.Recheck = task.ErrIdentity }
	if out, err := e.call(handofffixture.Allowed).Status(context.Background(), asking); err == nil {
		t.Fatal("told after the grant was withdrawn", out)
	}
}

func TestStatusTellsWhatTheTaskCanDoNow(t *testing.T) {
	e := start(t)
	id := e.created("op")
	if s := e.status(id); s.Row.Lifecycle != task.Running || s.Capabilities != (task.Capabilities{Message: true, Cancel: true}) || !s.MayNeedApproval || !s.Reference.Complete(task.Codex) {
		t.Fatal(s)
	}
	e.Grant.Control = false
	e.Grant.ApprovalPolicy = "never"
	if s := e.status(id); s.Capabilities != (task.Capabilities{}) || s.MayNeedApproval {
		t.Fatal("control without the right to it", s)
	}
	e.Grant.Control = true
	e.Codex.End("op", task.Failed, "")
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
		out, err := e.call(handofffixture.Allowed).Result(context.Background(), ResultQuery{TaskID: id, DispatchID: "op"})
		if err != nil || s.Observed || out.Observed || s.Row.Lifecycle != task.Running || out.Lifecycle != task.Running {
			t.Fatal(when, s, out, err)
		}
	}
	e.Codex.Down = true
	unseen("Codex does not answer")
	e.Codex.Down = false
	if s := e.status(id); !s.Observed || !s.Capabilities.Message {
		t.Fatal("a failed observation cost the steering", s)
	}
	e.Codex.End("op", task.Completed, "done")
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
	e.Codex.Hang = make(chan struct{})
	ctx, cancel := context.WithCancel(context.Background())
	ended := make(chan error, 1)
	go func() {
		_, err := e.call(handofffixture.Allowed).Status(ctx, StatusQuery{TaskID: id})
		ended <- err
	}()
	<-e.Codex.Hang
	cancel()
	select {
	case <-ended:
	case <-time.After(10 * time.Second):
		t.Fatal("the read outlives its call")
	}
	e.Codex.Hang = nil
	if s := e.status(id); !s.Observed || s.Row.Lifecycle != task.Running {
		t.Fatal("the next call is held back", s)
	}
	ctx, cancel = context.WithCancel(context.Background())
	e.Codex.End("op", task.Completed, "done")
	e.Codex.Seen = cancel
	_, _ = e.call(handofffixture.Allowed).Status(ctx, StatusQuery{TaskID: id})
	e.Codex.Seen, e.Codex.Down = nil, true
	if s := e.status(id); s.Row.Lifecycle != task.Completed || !s.Capabilities.Continue {
		t.Fatal("what was seen is lost", s)
	}
	if out, err := e.call(handofffixture.Allowed).Continue(context.Background(), ContinueCommand(following(id, "op", "next"))); err != nil || out.Receipt.State != task.Known {
		t.Fatal("a call that went cost the journal", out, err)
	}
}
