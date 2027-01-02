package operation

import (
	"slices"
	"testing"
)

func TestRecoverHandsTheValuesOn(t *testing.T) {
	held := &journal{}
	s := over(t, held)
	got, err := s.RecoverOperations(background, RecoverOperationsCommand{
		Fresh:     true,
		Partition: "partition",
	})
	if err != nil || *got != (RecoverOperationsResult{
		ObservationUnknown: true,
		Record:             stored,
		Outstanding:        true,
	}) || !slices.Equal(held.asked, []any{true, "partition"}) {
		t.Fatal(got, held.asked, err)
	}
	held.err = refused
	if got, err := s.RecoverOperations(background, RecoverOperationsCommand{
		Fresh:     true,
		Partition: "partition",
	}); got != nil || err != refused {
		t.Fatal(got, err)
	}
}
