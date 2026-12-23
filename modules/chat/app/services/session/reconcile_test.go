package session

import (
	"context"
	"errors"
	"slices"
	"sync"
	"testing"

	"github.com/legrch/farol/modules/chat/app/ports/client"
	"github.com/legrch/farol/modules/chat/domain/session"
)

type stored struct {
	tasks       []session.TaskBinding
	attempts    []session.Attempt
	tasksErr    error
	attemptsErr error
	deleted     *[]string
	deleteErr   error
}

func (s stored) Tasks(context.Context) ([]session.TaskBinding, error) { return s.tasks, s.tasksErr }

func (s stored) DeleteTask(_ context.Context, b session.Binding) error {
	if s.deleted != nil {
		*s.deleted = append(*s.deleted, b.TaskID)
	}
	return s.deleteErr
}

func (s stored) Sweep(_ context.Context, live session.Inventory, bindingFor func(string) session.Binding) (session.Swept, error) {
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
	released     []string
	fail, unheld bool
}

func (f *fences) Raise(_ context.Context, op, _ string) error {
	if f.unheld {
		return failed
	}
	f.raised = append(f.raised, op)
	return nil
}

func (f *fences) Lower(context.Context, string) error { return nil }

func (f *fences) Release(_ context.Context, task string) error {
	f.released = append(f.released, task)
	return nil
}

func (f *fences) Reconcile(_ context.Context, open []client.FencedSummary) error {
	if f.fail {
		return failed
	}
	f.reconciled = append(f.reconciled, open)
	return nil
}

func TestRecover(t *testing.T) {
	task := []session.TaskBinding{{Readable: true, Binding: binding}}
	recover := func(s stored, f *fences) RecoverResult {
		t.Helper()
		result, err := Recover(context.Background(), RecoverDependencies{Tasks: s, Fence: f}, RecoverCommand{})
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
	if got != (RecoverResult{Status: FenceReconciled, Unresolved: 2}) || len(f.reconciled) != 1 || !slices.Equal(f.reconciled[0], want) {
		t.Fatal(got, f.reconciled)
	}

	for code, s := range map[string]stored{
		storeUnreadable: {tasksErr: failed},
		taskUnreadable:  {tasks: []session.TaskBinding{{Key: "k"}}},
	} {
		f := &fences{}
		if got := recover(s, f); got != (RecoverResult{Status: FenceKept, Code: code}) || len(f.reconciled)+len(f.raised) != 0 {
			t.Fatal(got, f)
		}
	}
	f = &fences{}
	if got := recover(stored{tasks: task, attemptsErr: failed}, f); got.Code != storeUnreadable || len(f.reconciled) != 0 {
		t.Fatal(got)
	}

	f = &fences{fail: true}
	if got := recover(stored{tasks: task}, f); got != (RecoverResult{Status: FenceKept, Code: fenceUnreconciled, Held: true}) ||
		!slices.Equal(f.raised, []string{sentinel.OperationID}) {
		t.Fatal(got, f)
	}
	f = &fences{fail: true, unheld: true}
	if got := recover(stored{tasks: task}, f); got.Held || got.Code != fenceUnreconciled {
		t.Fatal(got)
	}
}

func TestViews(t *testing.T) {
	store := newMemory()
	if view, found := Shown(context.Background(), store, binding); found {
		t.Fatal(view)
	}
	s := session.New(binding)
	s.Phase, s.BlockedCode = session.OutcomeUnknown, ptr("SUMMARY_SUBMISSION_UNRESOLVED")
	s.LastCompletedRequest = &session.Request{Source: session.CanonicalHistory}
	store.sessions[binding] = s
	want := View{Epoch: s.Epoch, Phase: session.OutcomeUnknown, Source: session.CanonicalHistory, Code: "SUMMARY_SUBMISSION_UNRESOLVED"}
	if view, found := Shown(context.Background(), store, binding); !found || view != want {
		t.Fatal(view)
	}
	s.Phase = session.Active
	if view := ViewOf(s); view.Code != "" {
		t.Fatal("an active session shows no code", view)
	}
	for text, code := range map[string]string{
		"CONTEXT_SESSION_CORRUPT": "CONTEXT_SESSION_CORRUPT", "open x: denied": stateUnreadable,
	} {
		view, found := Shown(context.Background(), broken{store, errors.New(text)}, binding)
		if !found || view != (View{Epoch: 1, Phase: session.Blocked, Code: code}) {
			t.Fatal(view)
		}
	}
}

// broken is a store that cannot be read.
type broken struct {
	*memory
	err error
}

func (b broken) Load(context.Context, session.Binding) (session.Session, bool, error) {
	return session.Session{}, false, b.err
}

func ptr(value string) *string { return &value }

func TestRestoreAndDelete(t *testing.T) {
	store := newMemory()
	store.sessions[binding] = session.New(binding)
	f, deleted := &fences{}, []string{}
	tasks := stored{deleted: &deleted}
	c, err := NewContinuity(ContinuityDependencies{Owner: "owner", Profile: "profile", Store: store, Tasks: tasks, Fences: f, Gate: &sync.Mutex{}})
	if err != nil {
		t.Fatal(err)
	}
	restore := func(loaded bool) RestoreResult {
		t.Helper()
		result, err := c.Restore(context.Background(), RestoreCommand{Tasks: []string{binding.TaskID}, Loaded: loaded, ModelID: "farol/chatgpt"})
		if err != nil {
			t.Fatal(err)
		}
		return *result
	}
	got := restore(false)
	if len(got.Views) != 1 || got.Views[0].View.Phase != session.Active || len(got.Swept) != 0 || len(f.released) != 0 ||
		got.Fence.Status != FenceReconciled {
		t.Fatal(got, f.released)
	}
	if got := restore(true); !slices.Equal(got.Swept, []string{"gone"}) || !slices.Equal(f.released, []string{"gone"}) {
		t.Fatal(got, f.released)
	}
	f.released = nil
	if _, err := c.Delete(context.Background(), DeleteCommand{TaskID: "closed", ModelID: "farol/chatgpt"}); err != nil ||
		!slices.Equal(deleted, []string{"closed"}) || !slices.Equal(f.released, []string{"closed"}) {
		t.Fatal(err, deleted, f.released)
	}
	f.released, tasks.deleteErr = nil, failed
	c.deps.Tasks = tasks
	if _, err := c.Delete(context.Background(), DeleteCommand{TaskID: "held"}); err == nil || len(f.released) != 0 {
		t.Fatal("a refused delete keeps the fences", err, f.released)
	}
	if _, err := c.Delete(context.Background(), DeleteCommand{}); err != RequestInvalid {
		t.Fatal(err)
	}
}
