package operation

import (
	"slices"
	"testing"

	"github.com/legrch/farol/apps/engine/modules/chat/domain/operation"
)

func TestRetainHandsTheValuesOn(t *testing.T) {
	held := &journal{granted: true}
	s := over(t, held)
	got, err := s.Retain(background, RetainCommand{ID: "id", Result: operation.Result{State: operation.Completed}, BeforeDispatch: true})
	if err != nil || got.Record != stored || !slices.Equal(held.asked, []any{"id", operation.Result{State: operation.Completed}, true}) {
		t.Fatal(got, held.asked, err)
	}
	held.err = refused
	if got, err := s.Retain(background, RetainCommand{ID: "id", Result: operation.Result{State: operation.Completed}, BeforeDispatch: true}); got != nil || err != refused {
		t.Fatal(got, err)
	}
}
