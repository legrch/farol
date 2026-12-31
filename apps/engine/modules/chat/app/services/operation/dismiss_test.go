package operation

import (
	"slices"
	"testing"
)

func TestDismissHandsTheValuesOn(t *testing.T) {
	held := &journal{granted: true}
	s := over(t, held)
	got, err := s.Dismiss(background, DismissCommand{})
	if err != nil || got.Record != stored || got.Dismissed != "id" || !slices.Equal(held.asked, []any{}) {
		t.Fatal(got, held.asked, err)
	}
	held.err = refused
	if got, err := s.Dismiss(background, DismissCommand{}); got != nil || err != refused {
		t.Fatal(got, err)
	}
}
