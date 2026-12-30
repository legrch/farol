package task

import (
	"context"
	"errors"
	"sync"
	"testing"

	"github.com/legrch/farol/apps/engine/modules/task/app/ports/client"
	"github.com/legrch/farol/apps/engine/modules/task/app/ports/repo"
	"github.com/legrch/farol/apps/engine/modules/task/domain/task"
)

// refusingJournal answers every admission with one error and stores nothing.
type refusingJournal struct {
	*fakeJournal
	err error
}

func (j refusingJournal) Admit(context.Context, task.Intent, uint64, task.Task) (*repo.Admission, error) {
	return nil, j.err
}

// Only a journal without room says that nothing was stored. One that went away
// may hold the operation.
func TestAFullJournalIsUnavailableAndALostOneUnknown(t *testing.T) {
	for _, c := range []struct{ met, want error }{
		{task.ErrFull, task.ErrUnavailable},
		{task.ErrUnavailable, task.ErrUnknown},
		{task.ErrUnknown, task.ErrUnknown},
		{errors.New("lost admit acknowledgement"), task.ErrUnknown},
	} {
		_, j, a, f, _ := setup(task.Codex)
		s := newService(refusingJournal{j, c.met}, a, map[task.Provider]client.Provider{task.Codex: f}, nil)
		if out, err := s.Create(ctx, request(task.Codex)); out != nil || err != c.want || f.calls != 0 {
			t.Fatal(c.met, out, err, f.calls)
		}
	}
}

func TestLostAcknowledgementsNeverDispatchAgain(t *testing.T) {
	for _, window := range []string{"admit", "dispatch", "finish"} {
		t.Run(window, func(t *testing.T) {
			s, j, a, f, _ := setup(task.Codex)
			switch window {
			case "admit":
				j.failAdmit = true
			case "dispatch":
				f.dispatchErr = errors.New("lost provider acknowledgement")
			case "finish":
				j.failFinish = true
			}
			_, _ = s.Create(ctx, request(task.Codex))
			calls := f.calls
			reconnect := newService(j, a, map[task.Provider]client.Provider{task.Codex: f}, nil)
			r, err := reconnect.Create(ctx, request(task.Codex))
			if err != nil {
				t.Fatal(err)
			}
			want := task.Uncertain
			if window == "finish" {
				want = task.Known
			}
			if r.Receipt.State != want || f.calls != calls {
				t.Fatalf("replay %+v calls=%d", r, f.calls)
			}
			req := request(task.Codex)
			req.OperationID = "different-key"
			_, _ = reconnect.Create(ctx, req)
			if f.calls != calls {
				t.Fatal("fresh key duplicated task")
			}
		})
	}
}

func TestProgressSurvivesLostProviderAck(t *testing.T) {
	s, j, _, f, _ := setup(task.Codex)
	f.progress = []task.Reference{{ThreadID: "thread"}, reference(task.Codex, "turn-1")}
	f.dispatchErr = errors.New("lost terminal acknowledgement")
	r, err := s.Create(ctx, request(task.Codex))
	if err != nil || r.Receipt.State != task.Uncertain {
		t.Fatal(r, err)
	}
	if j.lineage["create-1"] != reference(task.Codex, "turn-1") {
		t.Fatal(j.lineage)
	}
	createReq := request(task.Codex)
	_, _ = s.Create(ctx, createReq)
	if f.calls != 1 {
		t.Fatal(f.calls)
	}
}

func TestFailedProgressCannotBeIgnoredByProvider(t *testing.T) {
	s, _, _, f, _ := setup(task.Codex)
	f.progress = []task.Reference{{ThreadID: "foreign"}, reference(task.Codex, "turn-1")}
	f.ignoreProgressError = true
	r, err := s.Create(ctx, request(task.Codex))
	if err != nil || r.Receipt.State != task.Uncertain {
		t.Fatal(r, err)
	}
}

func TestClaudeNeverInventsProviderTurnIdentity(t *testing.T) {
	s, _, _, f, _ := setup(task.Claude)
	f.receipt.Reference = task.Reference{SessionID: "session", TurnID: "invented-turn"}
	r, err := s.Create(ctx, request(task.Claude))
	if err != nil || r.Receipt.State != task.Uncertain {
		t.Fatal(r, err)
	}
}

func TestRejectionAfterLineageCannotReleaseFence(t *testing.T) {
	s, j, _, f, _ := setup(task.Codex)
	f.progress = []task.Reference{{ThreadID: "thread"}}
	f.receipt = task.Receipt{State: task.Rejected, Code: "TASK_PROVIDER_REFUSED"}
	r, err := s.Create(ctx, request(task.Codex))
	if err != nil || r.Receipt.State != task.Uncertain {
		t.Fatalf("contradictory receipt: %+v %v", r, err)
	}
	snapshot, _ := j.Read(ctx, "task-1")
	if snapshot.Pending != "create-1" || j.lineage["create-1"].ThreadID != "thread" {
		t.Fatal("lost uncertain lineage", snapshot)
	}
	query, err := s.Operation(ctx, OperationQuery{"create-1"})
	if err != nil || query.Lineage.ThreadID != "thread" || query.Receipt.State != task.Uncertain {
		t.Fatal("lost query lineage", query, err)
	}
	_, _ = s.Create(ctx, request(task.Codex))
	if f.calls != 1 {
		t.Fatal("replayed uncertain effect")
	}
}

// The one refusal that a thread does not contradict.
func TestACreateThatWasNotSentIsRefusedWithItsThread(t *testing.T) {
	refused := task.Receipt{State: task.Rejected, Code: task.NotSent}
	for at, settled := range map[task.Reference]bool{{ThreadID: "thread"}: true, {ThreadID: "thread", TurnID: "turn"}: false} {
		s, j, _, f, _ := setup(task.Codex)
		f.progress, f.receipt = []task.Reference{at}, refused
		r, err := s.Create(ctx, request(task.Codex))
		if err != nil || (r.Receipt == refused) != settled || !settled && r.Receipt.State != task.Uncertain {
			t.Fatal(at, r, err)
		}
		snapshot, _ := j.Read(ctx, "task-1")
		if (snapshot.Pending == "") != settled || (snapshot.Task.Lifecycle == task.Refused) != settled {
			t.Fatal(at, snapshot)
		}
	}
}

func TestConcurrentProviderCallbacksUseOwningInfraGate(t *testing.T) {
	s, j, _, f, _ := setup(task.Codex)
	f.dispatch = func(progress func(task.Reference) error) {
		var jobs sync.WaitGroup
		for range 32 {
			jobs.Go(func() {
				if err := progress(reference(task.Codex, "turn-1")); err != nil {
					t.Errorf("progress: %v", err)
				}
			})
		}
		jobs.Wait()
	}
	create(t, s, task.Codex)
	op, _ := j.Lookup(ctx, "create-1")
	if !op.Settled || op.Lineage != reference(task.Codex, "turn-1") {
		t.Fatalf("lineage: %+v", op)
	}
}

func TestProgressPublicationLossCannotBeSettledByProviderReceipt(t *testing.T) {
	s, j, _, f, _ := setup(task.Codex)
	j.failProgress = true
	f.progress = []task.Reference{reference(task.Codex, "turn-1")}
	f.ignoreProgressError = true
	out, err := s.Create(ctx, request(task.Codex))
	if err != nil || out.Receipt.State != task.Uncertain {
		t.Fatalf("create: %+v %v", out, err)
	}
	op, _ := j.Lookup(ctx, "create-1")
	snapshot, _ := j.Read(ctx, "task-1")
	if op.Settled || op.Lineage != reference(task.Codex, "turn-1") || snapshot.Pending != "create-1" {
		t.Fatalf("lost progress fence: %+v %+v", op, snapshot)
	}
	replay, err := s.Create(ctx, request(task.Codex))
	if err != nil || replay.Receipt.State != task.Uncertain || f.calls != 1 {
		t.Fatalf("replay: %+v %v calls=%d", replay, err, f.calls)
	}
}

func TestCompletedDispatchRejectsLateProgress(t *testing.T) {
	s, j, _, f, _ := setup(task.Codex)
	var late func(task.Reference) error
	f.dispatch = func(progress func(task.Reference) error) { late = progress }
	create(t, s, task.Codex)
	if err := late(task.Reference{ThreadID: "foreign"}); !errors.Is(err, task.ErrUnknown) {
		t.Fatalf("late callback: %v", err)
	}
	op, _ := j.Lookup(ctx, "create-1")
	if !op.Settled || op.Lineage != (task.Reference{}) {
		t.Fatalf("late progress mutated journal: %+v", op)
	}
}

func TestLateMetadataChecksAuthorityWithoutChangingTerminalResult(t *testing.T) {
	s, j, a, _, _ := setup(task.Codex)
	create(t, s, task.Codex)
	s.Status(ctx, StatusQuery{"task-1"})
	op := j.ops["create-1"]
	e := task.ExecutionEvent{RunID: "task-1", DispatchID: "create-1", EventID: "late", StreamID: "stream", Generation: 1, SourceSequence: 1, TimestampMillis: 100, Kind: task.ToolStarted, Source: task.RuntimeEvidence, Reference: op.Receipt.Reference, ItemID: "item"}
	if err := s.recordExecution(ctx, e); err != nil {
		t.Fatal(err)
	}
	if len(j.ops["create-1"].Events.Events) != 0 || j.ops["create-1"].Receipt != op.Receipt {
		t.Fatal("late event changed terminal evidence")
	}
	a.denied = true
	if err := s.recordExecution(ctx, e); err == nil {
		t.Fatal("late event bypassed revoked authority")
	}
}

func TestRecordExecutionRefusesMalformedEventsBeforeAnyJournalRead(t *testing.T) {
	s, _, _, _, _ := setup(task.Codex)
	err := s.recordExecution(ctx, task.ExecutionEvent{})
	if !errors.Is(err, task.ErrInvalid) {
		t.Fatalf("empty event accepted: %v", err)
	}
}
