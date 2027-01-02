package conversation

import (
	"slices"
	"testing"
)

func TestRecoverHandsTheValuesOn(t *testing.T) {
	held := &record{}
	s := over(t, held)
	got, err := s.RecoverConversation(background, RecoverConversationCommand{FixtureOrigin: "origin"})
	if err != nil || *got != (RecoverConversationResult{
		Known:    stored,
		Address:  "address",
		SetAside: true,
	}) || !slices.Equal(held.asked, []any{"origin"}) {
		t.Fatal(got, held.asked, err)
	}
	held.err = refused
	if got, err := s.RecoverConversation(background, RecoverConversationCommand{FixtureOrigin: "origin"}); got != nil || err != refused {
		t.Fatal(got, err)
	}
}
