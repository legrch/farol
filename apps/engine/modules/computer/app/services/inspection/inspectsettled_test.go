package inspection

import (
	"context"
	"errors"
	"testing"

	"github.com/legrch/farol/apps/engine/modules/computer/domain/inspection"
)

func TestInspectSettledVisitorError(t *testing.T) {
	f := &fakeStores{}
	visitor := errors.New("visitor refused")
	q := InspectSettledQuery{Visit: func(inspection.SettledInspection) error { return visitor }}
	if _, err := New(f, f).InspectSettled(context.Background(), q); err != visitor {
		t.Fatal("visitor error wrapped", err)
	}
}
