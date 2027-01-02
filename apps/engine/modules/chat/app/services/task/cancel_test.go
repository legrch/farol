package task

import (
	"slices"
	"testing"
)

func TestCancelHandsTheValuesOn(t *testing.T) {
	held := &one{}
	s := over(t, held)
	got, err := s.CancelTask(ctx, CancelTaskCommand{
		ID:         "id",
		KeepRecord: true,
	})
	if err != nil || !got.Removed || got.Discard != beside || !slices.Equal(held.asked, []any{"id", true}) {
		t.Fatal(got, held.asked, err)
	}
	held.err = refused
	if got, err := s.CancelTask(ctx, CancelTaskCommand{
		ID:         "id",
		KeepRecord: true,
	}); got != nil || err != refused {
		t.Fatal(got, err)
	}
}
