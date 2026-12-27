package continuity

import (
	"context"
	"errors"
	"reflect"
	"testing"

	app "github.com/legrch/farol/apps/engine/modules/chat/app/services/session"
	"github.com/legrch/farol/apps/engine/modules/chat/domain/session"
)

// recovery is a labelled double of the launch's recovery.
type recovery struct {
	said  []any
	fence *app.RecoverResult
	err   error
}

func (r *recovery) Run(_ context.Context, cmd app.RunCommand) (*app.RunResult, error) {
	r.said = append(r.said, cmd)
	return &app.RunResult{Restored: true, Code: "C", Views: []app.TaskView{{TaskID: "task",
		View: app.View{Epoch: 2, Phase: session.Active, Source: session.CanonicalHistory, Code: "D"}}}}, r.err
}

func (r *recovery) Forget(_ context.Context, cmd app.ForgetCommand) (*app.ForgetResult, error) {
	r.said = append(r.said, cmd)
	return &app.ForgetResult{}, r.err
}

func (r *recovery) Concluded(app.ConcludedQuery) app.ConcludedResult {
	return app.ConcludedResult{Fence: r.fence}
}

func TestEveryCallReachesTheRecoveryAndKeepsItsError(t *testing.T) {
	ctx := context.Background()
	for _, failed := range []error{nil, errors.New("disk")} {
		owner := &recovery{err: failed}
		c := New(owner)
		recovered, ran := c.Recover(ctx, RecoverRequest{Tasks: []string{"task"}, Loaded: true})
		_, deleted := c.Delete(ctx, DeleteRequest{TaskID: "task"})
		if !errors.Is(ran, failed) || !errors.Is(deleted, failed) || (failed == nil) != (recovered != nil) {
			t.Fatal(ran, deleted, recovered)
		}
		want := []any{app.RunCommand{Tasks: []string{"task"}, Loaded: true}, app.ForgetCommand{TaskID: "task"}}
		if !reflect.DeepEqual(owner.said, want) {
			t.Fatal(owner.said)
		}
		shown := &RecoverResponse{Restored: true, Code: "C", Views: []View{{TaskID: "task", Epoch: 2, Phase: "active",
			Source: "canonical_history", Code: "D"}}}
		if failed == nil && !reflect.DeepEqual(recovered, shown) {
			t.Fatal(recovered)
		}
	}
}

func TestTheConclusionIsToldOnceThereIsOne(t *testing.T) {
	owner := &recovery{}
	c := New(owner)
	got, err := c.Conclusion(context.Background(), ConclusionRequest{})
	if err != nil || *got != (ConclusionResponse{}) {
		t.Fatal(got, err)
	}
	owner.fence = &app.RecoverResult{Status: app.FenceKept, Code: "C", Held: true}
	got, err = c.Conclusion(context.Background(), ConclusionRequest{})
	if err != nil || *got != (ConclusionResponse{Concluded: true, Status: "kept", Code: "C", Held: true}) {
		t.Fatal(got, err)
	}
}
