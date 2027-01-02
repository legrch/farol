package task

import (
	"slices"
	"testing"

	"github.com/legrch/farol/apps/engine/modules/chat/domain/task"
)

func TestSubmitHandsTheValuesOn(t *testing.T) {
	held := &one{}
	s := over(t, held)
	got, err := s.SubmitTask(ctx, SubmitTaskCommand{
		ID:    "id",
		Facts: task.Facts{Build: "build"},
		Saved: true,
	})
	if err != nil || !got.Granted || got.Message != "message" || len(got.Files) != 1 || got.Verdict != verdict || *got.Dropped != (CancelTaskResult{
		Removed: true,
		Discard: beside,
	}) || !slices.Equal(held.asked, []any{"id", "build", true}) {
		t.Fatal(got, held.asked, err)
	}
	held.err = refused
	if got, err := s.SubmitTask(ctx, SubmitTaskCommand{
		ID:    "id",
		Facts: task.Facts{Build: "build"},
		Saved: true,
	}); got != nil || err != refused {
		t.Fatal(got, err)
	}
}
