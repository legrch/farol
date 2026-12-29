package task

import (
	"errors"
	"testing"

	"github.com/legrch/farol/apps/engine/modules/task/app/ports/client"
	task "github.com/legrch/farol/apps/engine/modules/task/domain/task"
)

func TestResumeExactRejectsHistoricalParentBeforeProviderWork(t *testing.T) {
	_, j, a, f, d := setup(task.Claude)
	p := &exactParentCountingProvider{fakeProvider: f}
	s := newService(j, a, map[task.Provider]client.Provider{task.Claude: p}, d)
	create(t, s, task.Claude)
	complete(t, s)
	f.receipt.Reference = reference(task.Claude, "turn-2")
	if _, err := s.ResumeExact(ctx, ResumeExactCommand{"follow-up", "task-1", "next", "create-1"}); err != nil {
		t.Fatal(err)
	}
	f.observation.Reference = f.receipt.Reference
	complete(t, s)
	for _, parent := range []string{"", "bad\x00parent", "create-1", "foreign"} {
		t.Run(parent, func(t *testing.T) {
			before, _ := j.Read(ctx, "task-1")
			supports, calls, reads := p.supports, f.calls, f.reads
			_, err := s.ResumeExact(ctx, ResumeExactCommand{"third", "task-1", "next", parent})
			want := task.ErrIdentity
			if !task.ID(parent) {
				want = task.ErrInvalid
			}
			if !errors.Is(err, want) {
				t.Fatal(err, want)
			}
			after, _ := j.Read(ctx, "task-1")
			op, _ := j.Lookup(ctx, "third")
			if *after != *before || op != nil || p.supports != supports || f.calls != calls || f.reads != reads {
				t.Fatal("historical parent substituted latest or performed provider work")
			}
		})
	}
}

func TestResumeExactReplayBindsPayloadParentAndAction(t *testing.T) {
	s, j, _, f, _ := setup(task.Claude)
	create(t, s, task.Claude)
	complete(t, s)
	f.receipt.Reference = reference(task.Claude, "turn-2")
	req := ResumeExactCommand{"follow-up", "task-1", "next", "create-1"}
	out, err := s.ResumeExact(ctx, req)
	if err != nil || out.Receipt.State != task.Known || out.Receipt.Reference != reference(task.Claude, "turn-2") {
		t.Fatal(out, err)
	}
	op, _ := j.Lookup(ctx, req.OperationID)
	clean := op.Intent
	clean.Digest = ""
	if op.Intent.Action != task.Resume || op.Intent.Expected != reference(task.Claude, "turn-1") || op.Intent.Binding != binding(task.Claude) || op.Intent.Digest == s.fingerprint(clean, req.Message, "") {
		t.Fatal("guard/action/binding absent from admitted intent", op)
	}
	if replay, err := s.ResumeExact(ctx, req); err != nil || *replay != *out {
		t.Fatal(replay, err)
	}
	for _, mutate := range []func(*ResumeExactCommand){
		func(r *ResumeExactCommand) { r.ExpectedDispatchID = "follow-up" },
		func(r *ResumeExactCommand) { r.Message = "changed payload" },
		func(r *ResumeExactCommand) { r.TaskID = "other-task" },
	} {
		changed := req
		mutate(&changed)
		if _, err := s.ResumeExact(ctx, changed); !errors.Is(err, task.ErrConflict) {
			t.Fatal("changed exact replay accepted", err)
		}
	}
	if _, err := s.Control(ctx, ControlCommand{req.OperationID, req.TaskID, req.Message, task.Resume}); !errors.Is(err, task.ErrConflict) {
		t.Fatal("unguarded replay bypassed parent", err)
	}
	if _, err := s.ContinueExact(ctx, ContinueExactCommand{req.OperationID, req.TaskID, req.Message, req.ExpectedDispatchID}); !errors.Is(err, task.ErrConflict) {
		t.Fatal("ResumeExact aliased ContinueExact", err)
	}
	if f.calls != 2 {
		t.Fatal("replay dispatched", f.calls)
	}
}

func TestResumeExactSnapshotCASPreventsParentSubstitution(t *testing.T) {
	winner, j, a, f, d := setup(task.Claude)
	create(t, winner, task.Claude)
	complete(t, winner)
	blocked := &exactParentBarrierProvider{fakeProvider: &fakeProvider{caps: f.caps, receipt: task.Receipt{State: task.Known, Reference: task.Reference{SessionID: "session", InvocationID: "loser"}, Lifecycle: task.Running}}, entered: make(chan struct{}), release: make(chan struct{})}
	loser := newService(j, a, map[task.Provider]client.Provider{task.Claude: blocked}, d)
	done := make(chan error, 1)
	go func() {
		_, err := loser.ResumeExact(ctx, ResumeExactCommand{"loser", "task-1", "next", "create-1"})
		done <- err
	}()
	await(t, blocked.entered)
	f.receipt.Reference = reference(task.Claude, "turn-2")
	if _, err := winner.ResumeExact(ctx, ResumeExactCommand{"follow-up", "task-1", "winner", "create-1"}); err != nil {
		t.Fatal(err)
	}
	f.observation.Reference = f.receipt.Reference
	complete(t, winner)
	before, _ := j.Read(ctx, "task-1")
	close(blocked.release)
	if err := awaitError(t, done); !errors.Is(err, task.ErrUnknown) {
		t.Fatal("changed snapshot admitted stale session parent", err)
	}
	after, _ := j.Read(ctx, "task-1")
	op, _ := j.Lookup(ctx, "loser")
	if blocked.calls != 0 || f.calls != 2 || op != nil || *after != *before || after.Task.DispatchID != "follow-up" {
		t.Fatal("resume CAS substituted newer parent or sent effect")
	}
}

func TestResumeExactRejectsCrossedClaudeSessionOrInvocation(t *testing.T) {
	for _, ref := range []task.Reference{
		{SessionID: "other-session", InvocationID: "follow-up"},
		{SessionID: "session", InvocationID: "create-1"},
		{SessionID: "session", InvocationID: "crossed-invocation"},
	} {
		t.Run(ref.SessionID+"/"+ref.InvocationID, func(t *testing.T) {
			s, j, _, f, _ := setup(task.Claude)
			create(t, s, task.Claude)
			complete(t, s)
			before, _ := j.Lookup(ctx, "create-1")
			f.receipt.Reference = ref
			f.progress = []task.Reference{ref}
			req := ResumeExactCommand{"follow-up", "task-1", "next", "create-1"}
			out, err := s.ResumeExact(ctx, req)
			if err != nil || out.Receipt.State != task.Uncertain {
				t.Fatal("crossed lineage settled", out, err)
			}
			if replay, err := s.ResumeExact(ctx, req); err != nil || replay.Receipt.State != task.Uncertain || f.calls != 2 {
				t.Fatal("crossed lineage replayed", replay, err)
			}
			op, _ := j.Lookup(ctx, "follow-up")
			old, _ := j.Lookup(ctx, "create-1")
			if op.Settled || op.Lineage != (task.Reference{}) || old.Receipt != before.Receipt {
				t.Fatal("crossed session rewrote lineage or old result", op, old)
			}
		})
	}
}
