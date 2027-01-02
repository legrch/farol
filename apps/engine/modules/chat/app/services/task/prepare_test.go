package task

import (
	"slices"
	"testing"

	"github.com/legrch/farol/apps/engine/modules/chat/domain/operation"
	"github.com/legrch/farol/apps/engine/modules/chat/domain/task"
)

func TestPrepareHandsTheValuesOn(t *testing.T) {
	held := &one{}
	s := over(t, held)
	got, err := s.PrepareTask(ctx, PrepareTaskCommand{
		ID:        "id",
		Shown:     "shown",
		Kind:      operation.Readonly,
		Workspace: "w",
		Facts:     task.Facts{Build: "build"},
		Paths:     []string{"/a"},
	})
	if err != nil || !got.Until.Equal(until) || len(got.Files) != 1 || !slices.Equal(held.asked, []any{"id", "shown", operation.Readonly, "w", "build", "/a"}) {
		t.Fatal(got, held.asked, err)
	}
	held.err = refused
	if got, err := s.PrepareTask(ctx, PrepareTaskCommand{
		ID:        "id",
		Shown:     "shown",
		Kind:      operation.Readonly,
		Workspace: "w",
		Facts:     task.Facts{Build: "build"},
		Paths:     []string{"/a"},
	}); got != nil || err != refused {
		t.Fatal(got, err)
	}
}
