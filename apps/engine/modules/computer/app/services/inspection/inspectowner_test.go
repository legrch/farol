package inspection

import (
	"context"
	"errors"
	"testing"

	"github.com/legrch/farol/apps/engine/modules/computer/domain/inspection"
)

func TestInspectOwnerVisitorError(t *testing.T) {
	f := &fakeStores{}
	visitor := errors.New("visitor refused")
	q := InspectOwnerQuery{Visit: func(inspection.OwnerInspection) error { return visitor }}
	if _, err := New(f, f).InspectOwner(context.Background(), q); err != visitor {
		t.Fatal("visitor error wrapped", err)
	}
}
