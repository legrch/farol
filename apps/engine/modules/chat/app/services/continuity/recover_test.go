package continuity

import (
	"context"
	"slices"
	"testing"

	"github.com/legrch/farol/apps/engine/modules/chat/app/ports/client"
	"github.com/legrch/farol/apps/engine/modules/chat/domain/session"
)

func TestRecover(t *testing.T) {
	task := []session.TaskBinding{{Readable: true, Binding: binding}}
	recover := func(s stored, f *fences) session.Fence {
		t.Helper()
		result, err := reconcile(context.Background(), recoverDependencies{
			Tasks: s, Store: newMemory(), Engine: newEngine(), Fence: f,
		})
		if err != nil {
			t.Fatal(err)
		}
		return *result
	}

	f := &fences{}
	got := recover(stored{tasks: task, attempts: []session.Attempt{
		{OperationID: "prepared", Phase: session.Prepared},
		{OperationID: "sent", Phase: session.PossibleSend},
		{OperationID: "unknown", Phase: session.SentUnknown},
	}}, f)
	want := []client.FencedSummary{{OperationID: "sent", TaskID: binding.TaskID}, {OperationID: "unknown", TaskID: binding.TaskID}}
	if got != (session.Fence{Status: session.FenceReconciled, Unresolved: 2}) || len(f.reconciled) != 1 || !slices.Equal(f.reconciled[0], want) {
		t.Fatal(got, f.reconciled)
	}

	for code, s := range map[string]stored{
		storeUnreadable: {tasksErr: failed},
		taskUnreadable:  {tasks: []session.TaskBinding{{Key: "k"}}},
	} {
		f := &fences{}
		if got := recover(s, f); got != (session.Fence{Status: session.FenceKept, Code: code}) || len(f.reconciled)+len(f.raised) != 0 {
			t.Fatal(got, f)
		}
	}
	// A context whose session was never stored asked nothing.
	f = &fences{}
	if got := recover(stored{tasks: []session.TaskBinding{{Key: "k", Unstored: true}}, attemptsErr: failed}, f); got.Status != session.FenceReconciled || got.Unresolved != 0 {
		t.Fatal(got)
	}
	f = &fences{}
	if got := recover(stored{tasks: task, attemptsErr: failed}, f); got.Code != storeUnreadable || len(f.reconciled) != 0 {
		t.Fatal(got)
	}

	f = &fences{fail: true}
	if got := recover(stored{tasks: task}, f); got != (session.Fence{Status: session.FenceKept, Code: fenceUnreconciled, Held: true}) ||
		!slices.Equal(f.raised, []string{sentinel.OperationID}) {
		t.Fatal(got, f)
	}
	f = &fences{fail: true, unheld: true}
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
		s := session.New(binding)
		s.Phase, s.BlockedCode = phase, ptr(code)
		s.Operation = &session.Operation{Request: session.Request{OperationID: operation}}
		return s
	}
	for name, c := range map[string]struct {
		stored session.Session
		fails  bool
		open   int
	}{
		"blocked by its turn":    {blocked(session.Blocked, session.ContentOversized.Error(), "sent"), false, 0},
		"a cleanup that fails":   {blocked(session.Blocked, session.ContentInvalid.Error(), "sent"), true, 1},
		"blocked otherwise":      {blocked(session.Blocked, "CONTEXT_SUMMARY_STORE_FAILED", "sent"), false, 1},
		"another operation":      {blocked(session.Blocked, session.ContentInvalid.Error(), "other"), false, 1},
		"an unknown outcome":     {blocked(session.OutcomeUnknown, session.ContentInvalid.Error(), "sent"), false, 1},
		"no session to prove it": {session.Session{}, false, 1},
	} {
		t.Run(name, func(t *testing.T) {
			store, f := newMemory(), &fences{}
			if c.stored.Phase != "" {
				store.sessions[binding] = c.stored
			}
			e := newEngine()
			if c.fails {
				e.fail["conclude"] = failed
			}
			result, err := reconcile(context.Background(), recoverDependencies{
				Tasks: stored{tasks: task, attempts: attempts}, Store: store, Engine: e, Fence: f,
			})
			if err != nil || result.Unresolved != c.open || len(f.reconciled[0]) != c.open {
				t.Fatal(result, err, f.reconciled)
			}
		})
	}
}

// Nothing is concluded or lowered until everything was read.
func TestRecoverReadsEverythingFirst(t *testing.T) {
	concludable := session.New(binding)
	concluded := "CHECKPOINT_CONTENT_INVALID"
	concludable.Phase, concludable.BlockedCode = session.Blocked, &concluded
	concludable.Operation = &session.Operation{Request: session.Request{OperationID: "sent"}}
	attempts := []session.Attempt{{OperationID: "sent", Binding: binding, Phase: session.PossibleSend}}
	store, f := newMemory(), &fences{}
	store.sessions[binding] = concludable
	e := newEngine()
	result, err := reconcile(context.Background(), recoverDependencies{
		Tasks: stored{tasks: []session.TaskBinding{{Readable: true, Binding: binding}, {Key: "unreadable"}}, attempts: attempts},
		Store: store, Engine: e, Fence: f,
	})
	if err != nil || result.Status != session.FenceKept || len(e.effects) != 0 || len(f.reconciled)+len(f.raised) != 0 {
		t.Fatal(result, err, e.effects, f.reconciled)
	}
}

type stored struct {
	tasks       []session.TaskBinding
	attempts    []session.Attempt
	tasksErr    error
	attemptsErr error
	deleted     *[]string
	deleteErr   error
	sweepErr    error
}

func (s stored) Tasks(context.Context) ([]session.TaskBinding, error) { return s.tasks, s.tasksErr }

func (s stored) DeleteTask(_ context.Context, b session.Binding) error {
	if s.deleted != nil {
		*s.deleted = append(*s.deleted, b.TaskID)
	}
	return s.deleteErr
}

func (s stored) Sweep(_ context.Context, live session.Inventory, bindingFor func(string) session.Binding) (session.Swept, error) {
	if s.sweepErr != nil {
		return session.Swept{}, s.sweepErr
	}
	if !live.Loaded {
		return session.Swept{}, nil
	}
	return session.Swept{Deleted: []string{bindingFor("gone").TaskID}}, nil
}

func (s stored) Attempts(context.Context, session.Binding) ([]session.Attempt, error) {
	return s.attempts, s.attemptsErr
}

type fences struct {
	reconciled   [][]client.FencedSummary
	raised       []string
	lowered      []string
	released     []string
	fail, unheld bool
	deaf         bool
	// standing and unlisted are what Standing answers; listed counts it.
	standing bool
	unlisted error
	listed   int
	// during runs while Standing lists.
	during func()
}

func (f *fences) Raise(_ context.Context, op, _ string) error {
	if f.unheld {
		return failed
	}
	f.raised = append(f.raised, op)
	return nil
}

func (f *fences) Lower(_ context.Context, op string) error {
	f.lowered = append(f.lowered, op)
	return nil
}

func (f *fences) Release(_ context.Context, task string) error {
	if f.deaf {
		return failed
	}
	f.released = append(f.released, task)
	return nil
}

func (f *fences) Standing(context.Context) (bool, error) {
	f.listed++
	if f.during != nil {
		f.during()
	}
	return f.standing, f.unlisted
}

func (f *fences) Reconcile(_ context.Context, open []client.FencedSummary) error {
	if f.fail {
		return failed
	}
	f.reconciled = append(f.reconciled, open)
	return nil
}
func ptr(value string) *string { return &value }
