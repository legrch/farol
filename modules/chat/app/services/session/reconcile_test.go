package session

import (
	"context"
	"errors"
	"slices"
	"testing"

	"github.com/legrch/farol/modules/chat/app/ports/client"
	"github.com/legrch/farol/modules/chat/domain/session"
)

type stored struct {
	tasks       []session.TaskBinding
	attempts    []session.Attempt
	tasksErr    error
	attemptsErr error
}

func (s stored) Tasks(context.Context) ([]session.TaskBinding, error) { return s.tasks, s.tasksErr }

func (s stored) Attempts(context.Context, session.Binding) ([]session.Attempt, error) {
	return s.attempts, s.attemptsErr
}

type fences struct {
	reconciled   [][]client.FencedSummary
	raised       []string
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
