package approval

import (
	"strings"
	"testing"

	"github.com/legrch/farol/apps/engine/modules/chat/domain"
)

func TestObservationWindow(t *testing.T) {
	o := AccountObservation{
		State:            "observed",
		Source:           "provider-session-v1",
		PrincipalKey:     strings.Repeat("a", 64),
		ObservedAtMillis: 100,
		ExpiresAtMillis:  5102,
	}
	if err := o.Validate(domain.ErrApprovalInvalid); err != nil {
		t.Fatal(err)
	}
	for now, want := range map[uint64]bool{
		0:                 false,
		99:                false,
		100:               true,
		5100:              true,
		5101:              false,
		MaxSafeMillis + 1: false,
	} {
		if o.FreshAt(now) != want {
			t.Errorf("now %d, want fresh %t", now, want)
		}
	}
	o.ExpiresAtMillis = 5100
	if o.FreshAt(5100) || !o.FreshAt(5099) {
		t.Fatal("expiry")
	}
	o.ExpiresAtMillis = o.ObservedAtMillis
	if o.Validate(domain.ErrApprovalInvalid) != domain.ErrApprovalInvalid || o.Validate(domain.ErrApprovalStale) != domain.ErrApprovalStale {
		t.Fatal("malformed interval")
	}
}
