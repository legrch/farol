package selftest

import (
	"context"
	"errors"
	"fmt"
	"testing"
)

func TestEachRefusalHasItsOutcomeAndAnyOtherFailureNone(t *testing.T) {
	for err, want := range map[error]string{
		errRequest:     "refused invalid_ingress_request",
		errUnavailable: "unavailable COMPUTER_AUTHORITY_STORE_UNAVAILABLE",
		errRefused:     "refused COMPUTER_SELFTEST_UNAVAILABLE",
		errMarker:      "unknown COMPUTER_SELFTEST_MARKER_UNKNOWN",
		errReservation: "unknown COMPUTER_SELFTEST_RESERVATION_UNKNOWN",
	} {
		out, failed := refusal(fmt.Errorf("wrapped: %w", err))
		if failed != nil || out == nil || out.Status+" "+out.Code != want {
			t.Fatal(err, out, failed)
		}
	}
	lost := errors.New("lost")
	if out, err := refusal(lost); out != nil || err != lost {
		t.Fatal(out, err)
	}
	if ended(&struct{}{}) != context.Canceled {
		t.Fatal("ended")
	}
}
