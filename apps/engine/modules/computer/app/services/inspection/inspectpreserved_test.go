package inspection

import (
	"context"
	"errors"
	"testing"

	"github.com/legrch/farol/apps/engine/modules/computer/domain/inspection"
)

func TestInspectPreservedVisitorError(t *testing.T) {
	f := &fakeStores{}
	visitor := errors.New("visitor refused")
	q := InspectPreservedQuery{Visit: func(inspection.PreservedInspection) error { return visitor }}
	if _, err := New(f, f).InspectPreserved(context.Background(), q); err != visitor {
		t.Fatal("visitor error wrapped", err)
	}
}
