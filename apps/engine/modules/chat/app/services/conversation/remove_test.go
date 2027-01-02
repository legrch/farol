package conversation

import (
	"slices"
	"testing"
)

func TestRemoveHandsTheValuesOn(t *testing.T) {
	held := &record{}
	s := over(t, held)
	got, err := s.Remove(background, RemoveCommand{})
	if err != nil || *got != (RemoveResult{
		Known:     stored,
		Dismissed: "id",
	}) || !slices.Equal(held.asked, []any{}) {
		t.Fatal(got, held.asked, err)
	}
	held.err = refused
	if got, err := s.Remove(background, RemoveCommand{}); got != nil || err != refused {
		t.Fatal(got, err)
	}
}
