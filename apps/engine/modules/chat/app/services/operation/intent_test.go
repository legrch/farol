package operation

import (
	"slices"
	"testing"
)

func TestIntentHandsTheValuesOn(t *testing.T) {
	held := &journal{granted: true}
	s := over(t, held)
	got, err := s.Intent(background, IntentCommand{ID: "id"})
	if err != nil || got.Record != stored || !got.Granted || !slices.Equal(held.asked, []any{"id"}) {
		t.Fatal(got, held.asked, err)
	}
	held.err = refused
	if got, err := s.Intent(background, IntentCommand{ID: "id"}); got != nil || err != refused {
		t.Fatal(got, err)
	}
}
