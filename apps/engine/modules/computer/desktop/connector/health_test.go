package connector

import (
	"context"
	"reflect"
	"testing"

	"github.com/legrch/farol/apps/engine/modules/computer/app/ports/client"
	connectorsvc "github.com/legrch/farol/apps/engine/modules/computer/app/services/connector"
)

func healthTestMillis(value uint64) *uint64 { return &value }

func TestHealthOfCopiesTheOwnerObservation(t *testing.T) {
	observed := &connectorsvc.ObserveHealthResult{State: "stale", Reason: "poll_stale", LocalReady: true, ObservedAtMillis: healthTestMillis(1),
		ValidUntilMillis: healthTestMillis(2), LastPollSuccessMillis: healthTestMillis(3), LastResponseAcceptedMillis: healthTestMillis(4), NextRetryMillis: healthTestMillis(5)}
	want := &client.ConnectorHealth{State: "stale", Reason: "poll_stale", LocalReady: true, ObservedAtMillis: healthTestMillis(1),
		ValidUntilMillis: healthTestMillis(2), LastPollSuccessMillis: healthTestMillis(3), LastResponseAcceptedMillis: healthTestMillis(4), NextRetryMillis: healthTestMillis(5)}
	if got := HealthOf(observed); !reflect.DeepEqual(got, want) {
		t.Fatalf("health = %+v; want %+v", got, want)
	}
}

func TestOwnerStoppedHealthNeedsAnOwner(t *testing.T) {
	c := &Connector{}
	for _, parts := range []*Parts{nil, {}} {
		if out, err := c.ObserveOwnerStoppedHealth(context.Background(), parts, "instance"); out != nil || err == nil {
			t.Fatal(out, err)
		}
	}
}
