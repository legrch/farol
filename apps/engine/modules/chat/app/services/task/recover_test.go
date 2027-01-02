package task

import (
	"slices"
	"testing"
)

func TestRecoverHandsTheValuesOn(t *testing.T) {
	held := &one{}
	s := over(t, held)
	err := s.RecoverTask(ctx)
	if err != nil || !slices.Equal(held.asked, []any{}) {
		t.Fatal(held.asked, err)
	}
	held.err = refused
	if err := s.RecoverTask(ctx); err != refused {
		t.Fatal(err)
	}
}
