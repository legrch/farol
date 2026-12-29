package task

import (
	"context"
	"encoding/json"
	"errors"
	"testing"

	"github.com/legrch/farol/apps/engine/modules/task/app/ports/client"
	task "github.com/legrch/farol/apps/engine/modules/task/domain/task"
)

// Exact-parent tests exercise the existing atomic journal CAS, not a provider
// permission, filesystem durability or a native installed capability.
type exactParentCountingProvider struct {
	*fakeProvider
	supports int
}

func (p *exactParentCountingProvider) Supports(c context.Context, b task.Binding) (task.Capabilities, error) {
	p.supports++
	return p.fakeProvider.Supports(c, b)
}

func TestContinueExactRejectsDifferentParentBeforeAnyProviderWork(t *testing.T) {
	for _, parent := range []string{"", "bad\x00parent", "foreign-dispatch", "stale-dispatch"} {
		t.Run(parent, func(t *testing.T) {
			_, j, a, f, d := setup(task.Codex)
			p := &exactParentCountingProvider{fakeProvider: f}
			s := newService(j, a, map[task.Provider]client.Provider{task.Codex: p}, d)
			create(t, s, task.Codex)
			complete(t, s)
			before, _ := j.Read(ctx, "task-1")
			supports := p.supports
			_, err := s.ContinueExact(ctx, ContinueExactCommand{"next", "task-1", "next", parent})
			want := task.ErrIdentity
			if !task.ID(parent) {
				want = task.ErrInvalid
			}
			if !errors.Is(err, want) {
				t.Fatal(err, want)
			}
			after, _ := j.Read(ctx, "task-1")
			op, _ := j.Lookup(ctx, "next")
			if *after != *before || op != nil || p.supports != supports || f.calls != 1 || f.reads != 1 {
				t.Fatal("rejected parent changed task, journal or provider")
			}
		})
	}
}

func TestContinueExactBindsRequestedParentInReplay(t *testing.T) {
	s, j, _, f, _ := setup(task.Codex)
	create(t, s, task.Codex)
	complete(t, s)
	f.receipt.Reference = reference(task.Codex, "turn-2")
	req := ContinueExactCommand{"follow-up", "task-1", "next", "create-1"}
	out, err := s.ContinueExact(ctx, req)
	if err != nil || out.Receipt.State != task.Known || out.Receipt.Reference != reference(task.Codex, "turn-2") {
		t.Fatal(out, err)
	}
	op, _ := j.Lookup(ctx, req.OperationID)
	if op.Intent.Expected != reference(task.Codex, "turn-1") || op.Intent.Binding != binding(task.Codex) || op.Intent.OperationID == req.ExpectedDispatchID {
		t.Fatal("requested parent/provider identity was substituted", op)
	}
	clean := op.Intent
	clean.Digest = ""
	if op.Intent.Digest == s.fingerprint(clean, req.Message, "") {
		t.Fatal("exact guard absent from durable fingerprint")
	}
	if replay, err := s.ContinueExact(ctx, req); err != nil || *replay != *out {
		t.Fatal(replay, err)
	}
	changed := req
	changed.ExpectedDispatchID = "follow-up"
	if _, err := s.ContinueExact(ctx, changed); !errors.Is(err, task.ErrConflict) {
		t.Fatal(err)
	}
	if _, err := s.Control(ctx, ControlCommand{req.OperationID, req.TaskID, req.Message, task.Continue}); !errors.Is(err, task.ErrConflict) {
		t.Fatal("unguarded replay bypassed guard", err)
	}
	if f.calls != 2 {
		t.Fatal("replay dispatched", f.calls)
	}
}

type exactParentBarrierProvider struct {
	*fakeProvider
	entered, release chan struct{}
}

func (p *exactParentBarrierProvider) Supports(c context.Context, b task.Binding) (task.Capabilities, error) {
	close(p.entered)
	<-p.release
	return p.fakeProvider.Supports(c, b)
}

func TestContinueExactSnapshotCASPreventsParentSubstitution(t *testing.T) {
	winner, j, a, f, d := setup(task.Codex)
	create(t, winner, task.Codex)
	complete(t, winner)
	blocked := &exactParentBarrierProvider{fakeProvider: &fakeProvider{caps: f.caps, receipt: task.Receipt{State: task.Known, Reference: reference(task.Codex, "turn-3"), Lifecycle: task.Running}}, entered: make(chan struct{}), release: make(chan struct{})}
	loser := newService(j, a, map[task.Provider]client.Provider{task.Codex: blocked}, d)
	done := make(chan error, 1)
	go func() {
		_, err := loser.ContinueExact(ctx, ContinueExactCommand{"loser", "task-1", "next", "create-1"})
		done <- err
	}()
	await(t, blocked.entered)
	f.receipt.Reference = reference(task.Codex, "turn-2")
	if _, err := winner.ContinueExact(ctx, ContinueExactCommand{"winner", "task-1", "winner", "create-1"}); err != nil {
		t.Fatal(err)
	}
	f.observation.Reference = f.receipt.Reference
	complete(t, winner)
	before, _ := j.Read(ctx, "task-1")
	close(blocked.release)
	if err := awaitError(t, done); !errors.Is(err, task.ErrUnknown) {
		t.Fatal("changed snapshot accepted", err)
	}
	after, _ := j.Read(ctx, "task-1")
	op, _ := j.Lookup(ctx, "loser")
	if blocked.calls != 0 || f.calls != 2 || op != nil || *after != *before || after.Task.DispatchID != "winner" {
		t.Fatal("CAS substituted the later completed parent or sent an effect")
	}
}

func TestContinueExactLostAcknowledgementsNeverReplayEffects(t *testing.T) {
	for _, window := range []string{"admit", "provider", "progress", "finish", "rejected"} {
		t.Run(window, func(t *testing.T) {
			s, j, _, f, _ := setup(task.Codex)
			create(t, s, task.Codex)
			complete(t, s)
			f.receipt.Reference = reference(task.Codex, "turn-2")
			switch window {
			case "admit":
				j.failAdmit = true
			case "provider":
				f.progress = []task.Reference{f.receipt.Reference}
				f.dispatchErr = errors.New("lost provider acknowledgement")
			case "progress":
				f.progress = []task.Reference{f.receipt.Reference}
				j.failProgress = true
			case "finish":
				j.failFinish = true
			case "rejected":
				f.receipt = task.Receipt{State: task.Rejected, Code: "PROVIDER_REFUSED"}
			}
			req := ContinueExactCommand{"follow-up", "task-1", "next", "create-1"}
			first, err := s.ContinueExact(ctx, req)
			if window == "admit" {
				if !errors.Is(err, task.ErrUnknown) {
					t.Fatal(first, err)
				}
			} else if err != nil || first.Receipt.State != task.Uncertain && window != "rejected" || window == "rejected" && first.Receipt.State != task.Rejected {
				t.Fatal(first, err)
			}
			calls := f.calls
			replay, err := s.ContinueExact(ctx, req)
			if err != nil {
				t.Fatal(replay, err)
			}
			// A lost Finish ACK is known only because this fixture actually retained
			// a settled receipt. Other uncertain windows remain pending/unknown.
			want := task.Uncertain
			if window == "finish" {
				want = task.Known
			}
			if window == "rejected" {
				want = task.Rejected
			}
			if replay.Receipt.State != want || f.calls != calls {
				t.Fatal(replay, f.calls, calls)
			}
			changed := req
			changed.ExpectedDispatchID = "foreign"
			if _, err := s.ContinueExact(ctx, changed); !errors.Is(err, task.ErrConflict) {
				t.Fatal(err)
			}
			if _, err := s.Control(ctx, ControlCommand{req.OperationID, req.TaskID, req.Message, task.Continue}); !errors.Is(err, task.ErrConflict) {
				t.Fatal(err)
			}
			if f.calls != calls {
				t.Fatal("uncertain/rejected operation replayed")
			}
		})
	}
}

func TestContinueExactConcurrentSameOperationHasOneEffect(t *testing.T) {
	s, _, _, f, _ := setup(task.Codex)
	create(t, s, task.Codex)
	complete(t, s)
	f.receipt.Reference = reference(task.Codex, "turn-2")
	req := ContinueExactCommand{"follow-up", "task-1", "next", "create-1"}
	start := make(chan struct{})
	done := make(chan error, 2)
	for n := 0; n < 2; n++ {
		go func() { <-start; _, err := s.ContinueExact(ctx, req); done <- err }()
	}
	close(start)
	for n := 0; n < 2; n++ {
		if err := awaitError(t, done); err != nil && !errors.Is(err, task.ErrUnknown) && !errors.Is(err, task.ErrIdentity) {
			t.Fatal(err)
		}
	}
	if f.calls != 2 {
		t.Fatal("concurrent replay sent duplicate effect", f.calls)
	}
}

func TestLegacyContinueDigestAndPositionalCallersRemainCompatible(t *testing.T) {
	s, j, _, f, _ := setup(task.Codex)
	create(t, s, task.Codex)
	complete(t, s)
	f.receipt.Reference = reference(task.Codex, "turn-2")
	req := ControlCommand{"follow-up", "task-1", "next", task.Continue}
	if _, err := s.Control(ctx, req); err != nil {
		t.Fatal(err)
	}
	op, _ := j.Lookup(ctx, req.OperationID)
	oldIntent := op.Intent
	oldIntent.Digest = ""
	bytes, err := json.Marshal(struct {
		Intent  task.Intent
		Message string
	}{oldIntent, req.Message})
	if err != nil || sum(bytes) != op.Intent.Digest {
		t.Fatal("legacy canonical digest changed", err)
	}
	if _, err := s.Control(ctx, req); err != nil {
		t.Fatal(err)
	}
	if _, err := s.ContinueExact(ctx, ContinueExactCommand{req.OperationID, req.TaskID, req.Message, "create-1"}); !errors.Is(err, task.ErrConflict) {
		t.Fatal("legacy operation upgraded implicitly", err)
	}
	if f.calls != 2 {
		t.Fatal(f.calls)
	}
}
