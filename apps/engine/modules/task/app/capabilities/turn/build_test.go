package turn

import (
	"context"
	"errors"
	"testing"

	capabilityport "github.com/legrch/farol/apps/engine/modules/task/app/ports/capability"
	clientport "github.com/legrch/farol/apps/engine/modules/task/app/ports/client"
	"github.com/legrch/farol/apps/engine/modules/task/domain"
	"github.com/legrch/farol/apps/engine/modules/task/domain/task"
)

func TestBuildNeedsTheOriginalClientAndResumesNothing(t *testing.T) {
	original := &struct {
		clientport.ProfileClient
	}{}
	_, route := ownerRoute(t, journal())
	authority := &fakeAuthority{binding: binding(task.Codex)}
	for name, build := range map[string]func() (capabilityport.HandoffTurn, error){
		"no client": func() (capabilityport.HandoffTurn, error) {
			return shared().Build(capabilityport.BuildParams{
				Route:     route,
				Over:      nil,
				Authority: authority,
				Effects:   false,
			})
		},
		"no authority": func() (capabilityport.HandoffTurn, error) {
			return shared().Build(capabilityport.BuildParams{
				Route:     route,
				Over:      original,
				Authority: nil,
				Effects:   false,
			})
		},
		"no route": func() (capabilityport.HandoffTurn, error) {
			return shared().Build(capabilityport.BuildParams{
				Route:     nil,
				Over:      original,
				Authority: authority,
				Effects:   true,
			})
		},
	} {
		if built, err := build(); built != nil || !errors.Is(err, domain.ErrUnavailable) {
			t.Fatal(name, built, err)
		}
	}
	if receipt, err := (&turn{}).Apply(context.Background(), capabilityport.HandoffEffect{Action: task.Resume}); err != domain.ErrUnsupported || receipt != (task.Receipt{}) {
		t.Fatal(receipt, err)
	}
}

func TestAnObservingTurnOnlyAnswersWhatIsStored(t *testing.T) {
	_, j, a, f := setup(task.Codex)
	store := &windowJournal{fakeJournal: j}
	s := observing(t, store, a, f)
	for _, e := range []capabilityport.HandoffEffect{
		{
			Action:      task.Create,
			OperationID: "create-1",
			TaskID:      "task-1",
			Message:     "bounded task",
			Selection:   request(task.Codex).Selection,
		},
		{Action: task.Continue, OperationID: "next", TaskID: "task-1", Message: "next", DispatchID: "create-1"},
		{Action: task.Message, OperationID: "steer", TaskID: "task-1", Message: "steer", DispatchID: "create-1"},
		{
			Action:      task.Cancel,
			OperationID: "stop",
			TaskID:      "task-1",
			DispatchID:  "create-1",
			Expected:    reference(task.Codex, "turn-1"),
		},
	} {
		if receipt, err := s.Apply(ctx, e); err != domain.ErrUnsupported || receipt != (task.Receipt{}) {
			t.Fatal(e.Action, receipt, err)
		}
	}
	if store.admits != 0 || len(j.ops) != 0 || f.calls != 0 {
		t.Fatal("an observing turn wrote or sent", store.admits, f.calls)
	}
	// What is stored is answered, and a refusal of it fences nothing.
	_, route := ownerRoute(t, j)
	sender, err := build(route, a, f, true)
	if err != nil {
		t.Fatal(err)
	}
	create(t, sender, task.Codex)
	reader, err := build(route, a, f, false)
	if err != nil {
		t.Fatal(err)
	}
	a.denied = true
	if _, err := reader.Create(ctx, request(task.Codex)); !errors.Is(err, domain.ErrState) {
		t.Fatal(err)
	}
	requireActive(t, route)
	a.denied = false
	if out, err := reader.Create(ctx, request(task.Codex)); err != nil || out.Receipt.State != task.Known || f.calls != 1 {
		t.Fatal(out, err, f.calls)
	}
}
