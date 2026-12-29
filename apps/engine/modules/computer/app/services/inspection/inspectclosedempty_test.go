package inspection

import (
	"context"
	"errors"
	"testing"

	"github.com/legrch/farol/apps/engine/modules/computer/domain/inspection"
)

func TestInspectClosedEmptyVisitorError(t *testing.T) {
	f := &fakeStores{}
	visitor := errors.New("visitor refused")
	q := InspectClosedEmptyQuery{Visit: func(inspection.EmptyInspection) error { return visitor }}
	if _, err := New(f, f).InspectClosedEmpty(context.Background(), q); err != visitor {
		t.Fatal("visitor error wrapped", err)
	}
}
