package conversation

import (
	"slices"
	"testing"

	"github.com/legrch/farol/apps/engine/modules/chat/domain/conversation"
)

func TestRetainHandsTheValuesOn(t *testing.T) {
	held := &record{}
	s := over(t, held)
	address := "address"
	got, err := s.Retain(background, RetainCommand{OperationID: "id", Outcome: "completed", Routed: true, Address: &address})
	if err != nil || got.Known != stored || !slices.Equal(held.asked, []any{"id", conversation.Outcome("completed"), true, "address"}) {
		t.Fatal(got, held.asked, err)
	}
	held.err = refused
	if got, err := s.Retain(background, RetainCommand{OperationID: "id", Outcome: "completed", Routed: true, Address: &address}); got != nil || err != refused {
		t.Fatal(got, err)
	}
}
