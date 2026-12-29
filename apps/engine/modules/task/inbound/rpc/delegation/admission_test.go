package delegation

import (
	"context"
	"errors"
	"testing"

	admissioncap "github.com/legrch/farol/apps/engine/modules/task/app/capabilities/admission"
	"github.com/legrch/farol/apps/engine/modules/task/domain/task"
	admissionct "github.com/legrch/farol/apps/engine/modules/task/inbound/peers/admission"
)

func TestIngressGateRefusesAnotherAdmissionAndObservesOnlyAnActiveOne(t *testing.T) {
	f := delegationTestSetup(t, task.Codex)
	ctx := context.Background()
	selected := f.selected(t, 1)
	g := delegationTestNew(t, selected)
	foreign := selected
	foreign.Scope.TurnID = "another-turn"
	other := delegationTestNew(t, foreign)
	_, err := g.Observe(ctx)
	delegationTestFailure(t, err, "TASK_STATE_REFUSED")
	if _, err = other.Resolve(ctx); err != nil {
		t.Fatal("absent admission refused a resolve", err)
	}
	if _, err = g.Create(ctx, "create", CreateRequest{Message: "first"}); err != nil {
		t.Fatal(err)
	}
	for name, call := range map[string]func() error{
		"resolve": func() error { _, err := other.Resolve(ctx); return err },
		"create": func() error {
			_, err := other.Create(ctx, "create-2", CreateRequest{Message: "x"})
			return err
		},
		"continue": func() error {
			_, err := other.Continue(ctx, "continue", ContinueRequest{DispatchID: "create", Message: "x"})
			return err
		},
		"resume": func() error {
			_, err := other.Resume(ctx, "resume", ResumeRequest{DispatchID: "create", Message: "x"})
			return err
		},
		"message": func() error {
			_, err := other.Message(ctx, "message", MessageRequest{DispatchID: "create", Message: "x"})
			return err
		},
		"observe": func() error { _, err := other.Observe(ctx); return err },
	} {
		t.Run(name, func(t *testing.T) { delegationTestFailure(t, call(), "TASK_IDENTITY_MISMATCH") })
	}
	if len(f.provider.dispatched) != 1 {
		t.Fatal("another admission reached the provider", f.provider.dispatched)
	}
}

type delegationTestAdmission struct {
	current []*task.CurrentBinding
}

func (a *delegationTestAdmission) WithCurrent(_ context.Context, inspect func(*task.CurrentBinding) error) error {
	if len(a.current) == 0 {
		return errors.New("owner withdrawn")
	}
	current := a.current[0]
	a.current = a.current[1:]
	return inspect(current)
}

func TestObserveRechecksTheAdmissionBeforeDisclosing(t *testing.T) {
	f := delegationTestSetup(t, task.Codex)
	ctx := context.Background()
	selected := f.selected(t, 1)
	if _, err := delegationTestNew(t, selected).Create(ctx, "create", CreateRequest{Message: "first"}); err != nil {
		t.Fatal(err)
	}
	current := selected.Scope
	controller, err := admissioncap.New(&delegationTestAdmission{current: []*task.CurrentBinding{&current}}, selected.Scope)
	if err != nil {
		t.Fatal(err)
	}
	selected.Admission = admissionct.New(controller)
	out, err := delegationTestNew(t, selected).Observe(ctx)
	if out != nil {
		t.Fatal("status disclosed without a second admission read", out)
	}
	delegationTestFailure(t, err, "TASK_UNAVAILABLE")
}
