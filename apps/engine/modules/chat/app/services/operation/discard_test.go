package operation

import (
	"slices"
	"testing"
)

func TestDiscardHandsTheValuesOn(t *testing.T) {
	held := &journal{granted: true}
	s := over(t, held)
	got, err := s.Discard(background, DiscardCommand{ID: "id"})
	if err != nil || got.Record != stored || !slices.Equal(held.asked, []any{"id"}) {
		t.Fatal(got, held.asked, err)
	}
	held.err = refused
	if got, err := s.Discard(background, DiscardCommand{ID: "id"}); got != nil || err != refused {
		t.Fatal(got, err)
	}
}
