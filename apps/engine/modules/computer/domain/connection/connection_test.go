package connection

import "testing"

// These value fixtures exercise policy only, never native or provider behavior.
func fixture() (Facts, *Sample) {
	return Facts{
		NowMillis:          200_000,
		Current:            true,
		ExpectedInstanceID: "runtime_1-A",
	}, &Sample{
		SnapshotAtMillis:       200_000,
		RuntimeInstanceID:      "runtime_1-A",
		RuntimeStartedAtMillis: 1_000,
		RuntimeLifecycle:       "running",
		Live:                   true,
		Ready:                  true,
		ControlPlane: &ControlPlane{
			Status:           "ok",
			State:            "idle",
			ObservedAtMillis: millis(200_000),
			Details: &ControlPlaneDetails{
				LastAttemptMillis:     millis(199_000),
				LastSuccessMillis:     millis(199_000),
				ConfiguredWaitSeconds: 30,
				EffectiveWaitSeconds:  30,
				DeadlineSeconds:       60,
			},
		},
	}
}

func text(value string) *string { return &value }

func deliveryFixture() *Delivery {
	return &Delivery{
		Status:           "ok",
		State:            "accepted",
		ObservedAtMillis: millis(200_000),
		Details: &DeliveryDetails{
			Attempts:           1,
			Accepted:           1,
			LastAcceptedMillis: millis(198_000),
			Disposition:        "accepted",
		},
	}
}

func assertState(t *testing.T, got Observation, state State, reason Reason) {
	t.Helper()
	if got.State != state || got.Reason != reason {
		t.Fatalf("state/reason = %s/%s, want %s/%s; observation: %+v", got.State, got.Reason, state, reason, got)
	}
}

func assertNoFacts(t *testing.T, got Observation) {
	t.Helper()
	if got.ObservedAtMillis != nil || got.ValidUntilMillis != nil || got.LastPollSuccessMillis != nil ||
		got.LastResponseAcceptedMillis != nil || got.NextRetryMillis != nil || got.LocalReady {
		t.Fatalf("unqualified facts retained: %+v", got)
	}
}

func assertMillis(t *testing.T, got *uint64, want uint64) {
	t.Helper()
	if got == nil || *got != want {
		t.Fatalf("timestamp = %v, want %d", got, want)
	}
}

func TestObservationBuilders(t *testing.T) {
	empty := bare(StateStopped, reasonOwnerStopped)
	assertState(t, empty, StateStopped, reasonOwnerStopped)
	assertNoFacts(t, empty)

	kept := Observation{
		ObservedAtMillis: millis(1),
		LocalReady:       true,
	}
	got := withState(kept, StateUnavailable, reasonHTTPUnavailable)
	assertState(t, got, StateUnavailable, reasonHTTPUnavailable)
	if got.ObservedAtMillis != kept.ObservedAtMillis || !got.LocalReady || kept.State != "" {
		t.Fatalf("facts lost or input changed: %+v, %+v", got, kept)
	}
	assertState(t, pending(kept, Facts{}, reasonLocalNotLive), StateChecking, reasonLocalNotLive)
	assertState(t, pending(kept, Facts{Reconnecting: true}, reasonLocalNotLive), StateReconnecting, reasonLocalNotLive)

	value := uint64(5)
	if copied := millis(value); copied == &value || *copied != 5 {
		t.Fatalf("millis = %v", copied)
	}
}
