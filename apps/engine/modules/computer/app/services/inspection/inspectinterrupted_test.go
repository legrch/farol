package inspection

import (
	"context"
	"errors"
	"testing"

	"github.com/legrch/farol/apps/engine/modules/computer/domain/inspection"
)

func TestInspectInterruptedVisitorError(t *testing.T) {
	f := &fakeStores{}
	visitor := errors.New("visitor refused")
	q := InspectInterruptedQuery{Visit: func(inspection.InterruptedInspection) error { return visitor }}
	if _, err := New(f, f).InspectInterrupted(context.Background(), q); err != visitor {
		t.Fatal("visitor error wrapped", err)
	}
}
