package task

import (
	"slices"
	"testing"

	"github.com/legrch/farol/apps/engine/modules/chat/domain/operation"
	"github.com/legrch/farol/apps/engine/modules/chat/domain/task"
)

func TestCurrentHandsTheValuesOn(t *testing.T) {
	held := &one{}
	s := over(t, held)
	got, err := s.ReadTask(ctx, ReadTaskQuery{
		Kind:      operation.Readonly,
		Workspace: "w",
		ID:        "id",
		Shown:     "shown",
		Facts:     task.Facts{Build: "build"},
	})
	if err != nil || *got != (ReadTaskResult{
		Refusal: "refusal",
		Verdict: verdict,
	}) || !slices.Equal(held.asked, []any{operation.Readonly, "w", "id", "shown", "build"}) {
		t.Fatal(got, held.asked, err)
	}
	held.err = refused
	if got, err := s.ReadTask(ctx, ReadTaskQuery{
		Kind:      operation.Readonly,
		Workspace: "w",
		ID:        "id",
		Shown:     "shown",
		Facts:     task.Facts{Build: "build"},
	}); got != nil || err != refused {
		t.Fatal(got, err)
	}
}
