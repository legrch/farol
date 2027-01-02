package versions

import (
	"context"
	"testing"
)

func TestOperationsReachTheVersionsOfTheirOwnProfileAlone(t *testing.T) {
	own := &kept{}
	other := &kept{}
	first := New(Deps{Versions: own})
	New(Deps{Versions: other})
	if err := first.RemoveOld(context.Background()); err != nil || own.calls != 1 || other.calls != 0 {
		t.Fatal(err, own.calls, other.calls)
	}
}
