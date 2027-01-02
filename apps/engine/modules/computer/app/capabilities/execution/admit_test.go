package execution

import (
	"context"
	"errors"
	"testing"

	"github.com/legrch/farol/apps/engine/modules/computer/domain/authority"
)

func TestRefusedExecutionReturnsNoTypedLease(t *testing.T) {
	refusal := errors.New("route lost")
	route := &Capability{Renewal: admissionDouble(func(context.Context) error { return refusal })}
	if lease, err := route.Admit(t.Context(), authority.List); err != refusal || lease != nil {
		t.Fatal(lease, err)
	}
}

// The pre-admission join refuses before the issuer is reached.
func TestRouteAdmissionJoinsFirst(t *testing.T) {
	cause := errors.New("refresh refused")
	route := &Capability{Renewal: admissionDouble(func(context.Context) error { return cause })}
	if lease, err := route.Admit(context.Background(), authority.List); lease != nil || err != cause {
		t.Fatal(err)
	}
	if lease, err := route.admitCatalogue(context.Background()); lease != nil || err != cause {
		t.Fatal(err)
	}
}

type admissionDouble func(context.Context) error

func (d admissionDouble) BeforeAdmission(ctx context.Context) error {
	return d(ctx)
}

type uncertaintyDouble func() bool

func (d uncertaintyDouble) Unknown() bool {
	return d()
}
