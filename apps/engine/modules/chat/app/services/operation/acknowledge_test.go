package operation

import (
	"slices"
	"testing"
)

func TestAcknowledgeHandsTheValuesOn(t *testing.T) {
	held := &journal{}
	s := over(t, held)
	got, err := s.AcknowledgeOperation(background, AcknowledgeOperationCommand{ID: "id"})
	if err != nil || got.Record != stored || !slices.Equal(held.asked, []any{"id"}) {
		t.Fatal(got, held.asked, err)
	}
	held.err = refused
	if got, err := s.AcknowledgeOperation(background, AcknowledgeOperationCommand{ID: "id"}); got != nil || err != refused {
		t.Fatal(got, err)
	}
}
