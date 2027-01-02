package execution

import (
	"context"
	"errors"
	"testing"

	"github.com/legrch/farol/apps/engine/modules/computer/domain/authority"
)

// A refused admission lends no lease.
func TestLendRefusesWithItsAdmission(t *testing.T) {
	refusal := errors.New("refresh refused")
	route := &Capability{Renewal: admissionDouble(func(context.Context) error { return refusal })}
	if deadline, current, err := route.Lend(context.Background(), authority.Read); err != refusal || current != nil || !deadline.IsZero() {
		t.Fatal("refused admission lent a lease", deadline, err)
	}
	if deadline, current, err := route.Lend(context.Background(), authority.Write); err != refusal || current != nil || !deadline.IsZero() {
		t.Fatal("refused admission lent a write lease", deadline, err)
	}
}

func TestLendChecksTheLeaseItAdmitted(t *testing.T) {
	f := newFixture(t)
	deadline, current, err := f.issuer.Lend(context.Background(), authority.Read)
	if err != nil || !deadline.Equal(f.clock.Now().Add(authority.OrdinaryExecutionLifetime)) || current(context.Background()) != nil {
		t.Fatal(deadline, err)
	}
	f.access.RevokeParticipant("main")
	refused(t, current(context.Background()), "COMPUTER_PARTICIPANT_NOT_FOUND")
}
