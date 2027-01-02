package conversation

import (
	"slices"
	"testing"
)

func TestRemoveHandsTheValuesOn(t *testing.T) {
	held := &record{}
	s := over(t, held)
	got, err := s.RemoveConversation(background)
	if err != nil || *got != (RemoveConversationResult{
		Known:     stored,
		Dismissed: "id",
	}) || !slices.Equal(held.asked, []any{}) {
		t.Fatal(got, held.asked, err)
	}
	held.err = refused
	if got, err := s.RemoveConversation(background); got != nil || err != refused {
		t.Fatal(got, err)
	}
}
