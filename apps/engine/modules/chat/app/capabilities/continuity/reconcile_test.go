package continuity

import (
	"context"
	"slices"
	"testing"

	"github.com/legrch/farol/apps/engine/modules/chat/domain"

	clientport "github.com/legrch/farol/apps/engine/modules/chat/app/ports/client"
	"github.com/legrch/farol/apps/engine/modules/chat/domain/session"
	"github.com/legrch/farol/tests/support/retained"
)

func TestRecover(t *testing.T) {
	task := []session.TaskBinding{{Readable: true, Binding: binding}}
	recover := func(s stored, f *fences) session.Fence {
		t.Helper()
		result, err := launch(Deps{
			Tasks:  s,
			Fences: f,
		}).reconcile(context.Background())
		if err != nil {
			t.Fatal(err)
		}
		return *result
	}

	f := &fences{}
	got := recover(stored{
		tasks: task,
		attempts: []session.Attempt{
			{OperationID: "prepared", Phase: session.Prepared},
			{OperationID: "sent", Phase: session.PossibleSend},
			{OperationID: "unknown", Phase: session.SentUnknown},
		},
	}, f)
	want := []clientport.FencedSummary{{
		OperationID: "sent",
		TaskID:      binding.TaskID,
	}, {
		OperationID: "unknown",
		TaskID:      binding.TaskID,
	}}
	if got != (session.Fence{
		Status:     session.FenceReconciled,
		Unresolved: 2,
	}) || len(f.reconciled) != 1 || !slices.Equal(f.reconciled[0], want) {
		t.Fatal(got, f.reconciled)
	}

	for code, s := range map[string]stored{
		storeUnreadable: {tasksErr: failed},
		taskUnreadable:  {tasks: []session.TaskBinding{{Key: "k"}}},
	} {
		f := &fences{}
		if got := recover(s, f); got != (session.Fence{
			Status: session.FenceKept,
			Code:   code,
		}) || len(f.reconciled)+len(f.raised) != 0 {
			t.Fatal(got, f)
		}
	}
	// A context whose session was never stored asked nothing.
	f = &fences{}
	if got := recover(stored{
		tasks: []session.TaskBinding{{
			Key:      "k",
			Unstored: true,
		}},
		attemptsErr: failed,
	}, f); got.Status != session.FenceReconciled || got.Unresolved != 0 {
		t.Fatal(got)
	}
	f = &fences{}
	if got := recover(stored{
		tasks:       task,
		attemptsErr: failed,
	}, f); got.Code != storeUnreadable || len(f.reconciled) != 0 {
		t.Fatal(got)
	}

	f = &fences{fail: true}
	if got := recover(stored{tasks: task}, f); got != (session.Fence{
		Status: session.FenceKept,
		Code:   fenceUnreconciled,
		Held:   true,
	}) ||
		!slices.Equal(f.raised, []string{sentinel.OperationID}) {
		t.Fatal(got, f)
	}
	f = &fences{
		fail:   true,
		unheld: true,
	}
	if got := recover(stored{tasks: task}, f); got.Held || got.Code != fenceUnreconciled {
		t.Fatal(got)
	}
}

// A session stored blocked by its completed turn ends that attempt; any other
// state of it keeps the fence.
func TestRecoverConcludes(t *testing.T) {
	task := []session.TaskBinding{{Readable: true, Binding: binding}}
	attempts := []session.Attempt{{OperationID: "sent", Binding: binding, Phase: session.PossibleSend}}
	blocked := func(phase session.Phase, code, operation string) session.Session {
		s := retained.Begun(session.New(binding), session.Request{
			OperationID:    operation,
			Source:         session.RetainedAgent,
			SourceBoundary: "boundary",
		})
		if phase == session.OutcomeUnknown {
			return retained.Unknown(s, code)
		}
		s, err := s.BlockContext(code)
		if err != nil {
			t.Fatal(err)
		}
		return s
	}
	for name, c := range map[string]struct {
		stored session.Session
		fails  bool
		open   int
	}{
		"blocked by its turn":    {blocked(session.Blocked, domain.ErrCheckpointContentOversized.Error(), "sent"), false, 0},
		"a cleanup that fails":   {blocked(session.Blocked, domain.ErrCheckpointContentInvalid.Error(), "sent"), true, 1},
		"blocked otherwise":      {blocked(session.Blocked, "CONTEXT_SUMMARY_STORE_FAILED", "sent"), false, 1},
		"another operation":      {blocked(session.Blocked, domain.ErrCheckpointContentInvalid.Error(), "other"), false, 1},
		"an unknown outcome":     {blocked(session.OutcomeUnknown, domain.ErrCheckpointContentInvalid.Error(), "sent"), false, 1},
		"no session to prove it": {session.Session{}, false, 1},
	} {
		t.Run(name, func(t *testing.T) {
			store, f := newMemory(), &fences{}
			if c.stored.Phase() != "" {
				store.sessions[binding] = c.stored
			}
			records := &traces{}
			if c.fails {
				records.fail = "deleteSummary"
			}
			result, err := launch(Deps{
				Tasks: stored{
					tasks:    task,
					attempts: attempts,
				},
				Store:  store,
				Traces: records,
				Fences: f,
			}).reconcile(context.Background())
			if err != nil || result.Unresolved != c.open || len(f.reconciled[0]) != c.open {
				t.Fatal(result, err, f.reconciled)
			}
		})
	}
}

// Nothing is concluded or lowered until everything was read.
func TestRecoverReadsEverythingFirst(t *testing.T) {
	concludable, err := retained.Begun(session.New(binding), session.Request{
		OperationID:    "sent",
		Source:         session.RetainedAgent,
		SourceBoundary: "boundary",
	}).
		BlockContext("CHECKPOINT_CONTENT_INVALID")
	if err != nil {
		t.Fatal(err)
	}
	attempts := []session.Attempt{{OperationID: "sent", Binding: binding, Phase: session.PossibleSend}}
	store, f := newMemory(), &fences{}
	store.sessions[binding] = concludable
	records := &traces{}
	result, err := launch(Deps{
		Tasks: stored{
			tasks: []session.TaskBinding{{
				Readable: true,
				Binding:  binding,
			}, {Key: "unreadable"}},
			attempts: attempts,
		},
		Store:  store,
		Traces: records,
		Fences: f,
	}).reconcile(context.Background())
	if err != nil || result.Status != session.FenceKept || len(records.effects) != 0 || len(f.reconciled)+len(f.raised) != 0 {
		t.Fatal(result, err, records.effects, f.reconciled)
	}
}
