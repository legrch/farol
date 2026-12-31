package task

import (
	"slices"
	"testing"
)

func TestRecoverHandsTheValuesOn(t *testing.T) {
	held := &one{}
	s := over(t, held)
	got, err := s.Recover(ctx, RecoverCommand{})
	if err != nil || got == nil || !slices.Equal(held.asked, []any{}) {
		t.Fatal(got, held.asked, err)
	}
	held.err = refused
	if got, err := s.Recover(ctx, RecoverCommand{}); got != nil || err != refused {
		t.Fatal(got, err)
	}
}
