package inspection

import (
	"context"
	"errors"
	"testing"

	"github.com/legrch/farol/apps/engine/modules/computer/domain/inspection"
)

func TestInspectAccessVisitorError(t *testing.T) {
	f := &fakeStores{}
	visitor := errors.New("visitor refused")
	q := InspectAccessQuery{Visit: func(inspection.AccessInspection) error { return visitor }}
	if _, err := New(f, f).InspectAccess(context.Background(), q); err != visitor {
		t.Fatal("visitor error wrapped", err)
	}
}
