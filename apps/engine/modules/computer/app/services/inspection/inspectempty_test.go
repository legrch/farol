package inspection

import (
	"context"
	"testing"
)

func TestInspectEmptyRequiresAResult(t *testing.T) {
	f := &fakeStores{}
	if r, err := New(f, f).InspectEmpty(context.Background(), InspectEmptyQuery{}); r != nil || err != ErrUnavailable {
		t.Fatal("empty result without inspection accepted", err)
	}
}
