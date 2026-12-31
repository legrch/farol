package operation

import (
	"slices"
	"testing"

	"github.com/legrch/farol/apps/engine/modules/chat/domain/operation"
)

func TestPrepareHandsTheValuesOn(t *testing.T) {
	held := &journal{granted: true}
	s := over(t, held)
	got, err := s.Prepare(background, PrepareCommand{ID: "id", Kind: operation.Readonly})
	if err != nil || got.Record != stored || !slices.Equal(held.asked, []any{"id", operation.Readonly}) {
		t.Fatal(got, held.asked, err)
	}
	held.err = refused
	if got, err := s.Prepare(background, PrepareCommand{ID: "id", Kind: operation.Readonly}); got != nil || err != refused {
		t.Fatal(got, err)
	}
}
