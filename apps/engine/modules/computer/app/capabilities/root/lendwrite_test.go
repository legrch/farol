package root

import (
	"context"
	"errors"
	"testing"

	executioncap "github.com/legrch/farol/apps/engine/modules/computer/app/capabilities/execution"
)

func TestLendWriteAdmitsOnTheRouteOfTheSlot(t *testing.T) {
	refusal := errors.New("refused")
	parts := &Parts[methods]{Route: &executioncap.Capability{Renewal: admissionDouble(func(context.Context) error { return refusal })}}
	if _, held, err := parts.LendWrite(context.Background()); held != nil || err != refusal {
		t.Fatal(err)
	}
}
