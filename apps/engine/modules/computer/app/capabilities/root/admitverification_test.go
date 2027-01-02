package root

import (
	"context"
	"errors"
	"testing"

	executioncap "github.com/legrch/farol/apps/engine/modules/computer/app/capabilities/execution"
)

func TestAdmitVerificationAsksTheRouteOfTheSlot(t *testing.T) {
	refusal, joined := errors.New("refresh refused"), 0
	parts := &Parts[methods]{Route: &executioncap.Capability{BeforeAdmission: func(context.Context) error { joined++; return refusal }}}
	lease, err := New(newFixture(t).dependencies()).AdmitVerification(context.Background(), parts)
	if lease != nil || err != refusal || joined != 1 {
		t.Fatal("refused verification", lease, err, joined)
	}
}
