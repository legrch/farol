package operation

import (
	"slices"
	"testing"
)

func TestReadHandsTheValuesOn(t *testing.T) {
	held := &journal{granted: true}
	s := over(t, held)
	got, err := s.Read(background, ReadQuery{})
	if err != nil || got.Record != stored || !got.Found || !slices.Equal(held.asked, []any{}) {
		t.Fatal(got, held.asked, err)
	}
	held.err = refused
	if got, err := s.Read(background, ReadQuery{}); got != nil || err != refused {
		t.Fatal(got, err)
	}
}
