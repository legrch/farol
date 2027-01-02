package operation

import (
	"slices"
	"testing"
)

func TestRecoverHandsTheValuesOn(t *testing.T) {
	held := &journal{}
	s := over(t, held)
	got, err := s.Recover(background, RecoverCommand{
		Fresh:     true,
		Partition: "partition",
	})
	if err != nil || *got != (RecoverResult{
		ObservationUnknown: true,
		Record:             stored,
		Outstanding:        true,
	}) || !slices.Equal(held.asked, []any{true, "partition"}) {
		t.Fatal(got, held.asked, err)
	}
	held.err = refused
	if got, err := s.Recover(background, RecoverCommand{
		Fresh:     true,
		Partition: "partition",
	}); got != nil || err != refused {
		t.Fatal(got, err)
	}
}
