package task

import (
	"slices"
	"testing"
)

func TestRecoverHandsTheValuesOn(t *testing.T) {
	held := &one{}
	s := over(t, held)
	err := s.Recover(ctx, RecoverCommand{})
	if err != nil || !slices.Equal(held.asked, []any{}) {
		t.Fatal(held.asked, err)
	}
	held.err = refused
	if err := s.Recover(ctx, RecoverCommand{}); err != refused {
		t.Fatal(err)
	}
}
