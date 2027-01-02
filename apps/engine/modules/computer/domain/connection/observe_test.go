package connection

import (
	"math"
	"reflect"
	"strings"
	"testing"
)

func TestObserveTrustedPrecedence(t *testing.T) {
	tests := []struct {
		name   string
		facts  Facts
		state  State
		reason Reason
	}{
		{"owner stop overrides everything", Facts{
			OwnerStopped:     true,
			RecoveryRequired: true,
			Reconnecting:     true,
		}, StateStopped, reasonOwnerStopped},
		{"recovery overrides missing current snapshot", Facts{
			RecoveryRequired: true,
			Reconnecting:     true,
		}, StateActionRequired, reasonRecoveryRequired},
		{"not current overrides reconnecting", Facts{Reconnecting: true}, StateUnobserved, reasonNotCurrent},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			got := Observe(test.facts, nil)
			assertState(t, got, test.state, test.reason)
			assertNoFacts(t, got)
		})
	}
	facts, _ := fixture()
	got := Observe(facts, nil)
	assertState(t, got, StateUnobserved, reasonMissingSnapshot)
	assertNoFacts(t, got)
}

func TestObserveInvalidSnapshotHasNoFacts(t *testing.T) {
	tests := []struct {
		name   string
		change func(*Facts, *Sample)
		reason Reason
	}{
		{"zero clock", func(c *Facts, _ *Sample) { c.NowMillis = 0 }, reasonInvalidClock},
		{"unsafe clock", func(c *Facts, _ *Sample) { c.NowMillis = 1 << 53 }, reasonInvalidClock},
		{"overflow clock", func(c *Facts, _ *Sample) { c.NowMillis = math.MaxUint64 }, reasonInvalidClock},
		{"not current", func(c *Facts, _ *Sample) { c.Current = false }, reasonNotCurrent},
		{"missing expected instance", func(c *Facts, _ *Sample) { c.ExpectedInstanceID = "" }, reasonInvalidInstance},
		{"invalid expected instance", func(c *Facts, _ *Sample) { c.ExpectedInstanceID = "runtime.1" }, reasonInvalidInstance},
		{"long expected instance", func(c *Facts, _ *Sample) {
			c.ExpectedInstanceID = strings.Repeat("a", 129)
		}, reasonInvalidInstance},
		{"missing instance", func(_ *Facts, s *Sample) { s.RuntimeInstanceID = "" }, reasonInvalidInstance},
		{"non ASCII instance", func(_ *Facts, s *Sample) { s.RuntimeInstanceID = "runtime_é" }, reasonInvalidInstance},
		{"hostile instance", func(_ *Facts, s *Sample) { s.RuntimeInstanceID = "raw\nprovider text" }, reasonInvalidInstance},
		{"crossed instance", func(_ *Facts, s *Sample) { s.RuntimeInstanceID = "runtime_2" }, reasonInstanceMismatch},
		{"zero snapshot", func(_ *Facts, s *Sample) { s.SnapshotAtMillis = 0 }, reasonInvalidSnapshot},
		{"unsafe snapshot", func(_ *Facts, s *Sample) { s.SnapshotAtMillis = 1 << 53 }, reasonInvalidSnapshot},
		{"future snapshot", func(_ *Facts, s *Sample) { s.SnapshotAtMillis++ }, reasonInvalidSnapshot},
		{"zero start", func(_ *Facts, s *Sample) { s.RuntimeStartedAtMillis = 0 }, reasonInvalidSnapshot},
		{"unsafe start", func(_ *Facts, s *Sample) { s.RuntimeStartedAtMillis = 1 << 53 }, reasonInvalidSnapshot},
		{"future start", func(_ *Facts, s *Sample) {
			s.RuntimeStartedAtMillis = s.SnapshotAtMillis + 1
		}, reasonInvalidSnapshot},
		{"unsupported lifecycle", func(_ *Facts, s *Sample) { s.RuntimeLifecycle = "connected" }, reasonInvalidSnapshot},
		{"stale snapshot", func(c *Facts, _ *Sample) { c.NowMillis += 45_001 }, reasonStaleSnapshot},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			facts, sample := fixture()
			sample.ResponseDelivery = deliveryFixture()
			facts.Reconnecting = true
			test.change(&facts, sample)
			got := Observe(facts, sample)
			assertState(t, got, StateUnobserved, test.reason)
			assertNoFacts(t, got)
		})
	}
}

func TestObserveLocalReadinessAndReconnect(t *testing.T) {
	tests := []struct {
		name   string
		change func(*Sample)
		reason Reason
	}{
		{"not live", func(s *Sample) { s.Live = false }, reasonLocalNotLive},
		{"starting", func(s *Sample) { s.RuntimeLifecycle = "starting" }, reasonRuntimeStarting},
		{"draining", func(s *Sample) { s.RuntimeLifecycle = "draining" }, reasonRuntimeDraining},
		{"not ready", func(s *Sample) { s.Ready = false }, reasonLocalNotReady},
	}
	for _, test := range tests {
		for _, reconnecting := range []bool{false, true} {
			name := test.name
			if reconnecting {
				name += " trusted reconnect"
			}
			t.Run(name, func(t *testing.T) {
				facts, sample := fixture()
				facts.Reconnecting = reconnecting
				test.change(sample)
				got := Observe(facts, sample)
				state := StateChecking
				if reconnecting {
					state = StateReconnecting
				}
				assertState(t, got, state, test.reason)
				if got.LocalReady || got.LastPollSuccessMillis != nil {
					t.Fatalf("local pending observation became positive: %+v", got)
				}
				assertMillis(t, got.ObservedAtMillis, sample.SnapshotAtMillis)
			})
		}
	}
	facts, sample := fixture()
	facts.Reconnecting = true
	sample.ControlPlane = nil
	got := Observe(facts, sample)
	assertState(t, got, StateReconnecting, reasonReconnecting)
	if !got.LocalReady || got.LastPollSuccessMillis != nil {
		t.Fatalf("trusted reconnect/local readiness facts = %+v", got)
	}
}

func TestObserveRequiresPollingEvidence(t *testing.T) {
	tests := []struct {
		name   string
		change func(*Sample)
		reason Reason
	}{
		{"missing component", func(s *Sample) { s.ControlPlane = nil }, reasonPollingMissing},
		{"missing details", func(s *Sample) { s.ControlPlane.Details = nil }, reasonPollingMissing},
		{"missing observation", func(s *Sample) { s.ControlPlane.ObservedAtMillis = nil }, reasonPollingMissing},
		{"runtime limited", func(s *Sample) { s.RuntimeLimited = true }, reasonPollingLimited},
		{"snapshot truncated", func(s *Sample) { s.Truncated = true }, reasonPollingLimited},
		{"component limited", func(s *Sample) { s.ControlPlane.Limited = true }, reasonPollingLimited},
		{"disabled", func(s *Sample) { s.ControlPlane.Status = "disabled" }, reasonPollingDisabled},
		{"unknown", func(s *Sample) { s.ControlPlane.Status = "unknown" }, reasonPollingUnknown},
		{"unsupported status", func(s *Sample) { s.ControlPlane.Status = "raw-provider-error" }, reasonPollingUnsupported},
		{"unsupported state", func(s *Sample) { s.ControlPlane.State = "raw-provider-error" }, reasonPollingUnsupported},
		{"producer stop is not owner stop", func(s *Sample) { s.ControlPlane.State = "stopped" }, reasonPollingStopped},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			facts, sample := fixture()
			test.change(sample)
			got := Observe(facts, sample)
			assertState(t, got, StateUnobserved, test.reason)
			if !got.LocalReady || got.LastPollSuccessMillis != nil {
				t.Fatalf("local and transport facts were conflated: %+v", got)
			}
		})
	}
}

func TestObserveFreshnessBoundaries(t *testing.T) {
	tests := []struct {
		name    string
		now     uint64
		success uint64
		state   State
		reason  Reason
		until   uint64
	}{
		{"ordinary empty poll", 200_000, 199_000, StateRecentTransport, reasonRecentPollSuccess, 245_000},
		{"success exactly 90 seconds", 200_000, 110_000, StateRecentTransport, reasonRecentPollSuccess, 200_000},
		{"success older than 90 seconds", 200_000, 109_999, StateUnobserved, reasonStalePollSuccess, 245_000},
		{"snapshot exactly 45 seconds", 245_000, 199_000, StateRecentTransport, reasonRecentPollSuccess, 245_000},
		{"snapshot older than 45 seconds", 245_001, 199_000, StateUnobserved, reasonStaleSnapshot, 0},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			facts, sample := fixture()
			facts.NowMillis = test.now
			sample.ControlPlane.Details.LastSuccessMillis = millis(test.success)
			got := Observe(facts, sample)
			assertState(t, got, test.state, test.reason)
			if test.until == 0 {
				assertNoFacts(t, got)
				return
			}
			assertMillis(t, got.ValidUntilMillis, test.until)
			if test.state == StateRecentTransport {
				assertMillis(t, got.LastPollSuccessMillis, test.success)
			} else {
				assertMillis(t, got.LastPollSuccessMillis, test.success)
			}
		})
	}
	for _, state := range []string{"idle", "polling", "backpressured", "starting"} {
		t.Run("recent success in "+state, func(t *testing.T) {
			facts, sample := fixture()
			sample.ControlPlane.State = state
			got := Observe(facts, sample)
			assertState(t, got, StateRecentTransport, reasonRecentPollSuccess)
		})
	}
}

func TestObserveWaitingIsNotOutage(t *testing.T) {
	tests := []struct {
		name      string
		state     string
		age       float64
		success   *uint64
		wantState State
		reason    Reason
	}{
		{"OK alone is not green", "idle", 0, nil, StateUnobserved, reasonNoPollSuccess},
		{"initial polling", "polling", 1, nil, StateChecking, reasonWaitingWithoutSuccess},
		{"deadline equality", "polling", 60, nil, StateChecking, reasonWaitingWithoutSuccess},
		{"past deadline is not proven outage", "polling", 60.001, nil, StateUnobserved, reasonPollDeadlineExceeded},
		{"waiting after stale success", "polling", 1, millis(109_999), StateChecking, reasonWaitingWithStaleSuccess},
		{"backpressure without success", "backpressured", 0, nil, StateChecking, reasonBackpressuredWithoutSuccess},
		{"backpressure with stale success", "backpressured", 0, millis(109_999), StateChecking, reasonBackpressuredWithStaleSuccess},
		{"initial control plane", "starting", 0, nil, StateChecking, reasonNoPollSuccess},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			facts, sample := fixture()
			sample.ControlPlane.State = test.state
			details := sample.ControlPlane.Details
			details.LastSuccessMillis = test.success
			details.CurrentPollAgeSeconds = test.age
			if test.age > 1 {
				details.LastAttemptMillis = millis(facts.NowMillis - uint64(math.Round(test.age*1000)))
			}
			got := Observe(facts, sample)
			assertState(t, got, test.wantState, test.reason)
			if !reflect.DeepEqual(got.LastPollSuccessMillis, test.success) || got.NextRetryMillis != nil {
				t.Fatalf("waiting changed historical evidence or invented retry: %+v", got)
			}
		})
	}
}

func TestObserveDoesNotMutateOrAliasInputs(t *testing.T) {
	facts, sample := fixture()
	_, expected := fixture()
	sample.ResponseDelivery, expected.ResponseDelivery = deliveryFixture(), deliveryFixture()
	before := facts
	got, other := Observe(facts, sample), Observe(facts, sample)
	if facts != before || !reflect.DeepEqual(sample, expected) {
		t.Fatal("classification mutated supplied values")
	}
	for _, output := range []*uint64{got.ObservedAtMillis, got.ValidUntilMillis, got.LastPollSuccessMillis, got.LastResponseAcceptedMillis} {
		if output == sample.ControlPlane.ObservedAtMillis || output == sample.ControlPlane.Details.LastSuccessMillis ||
			output == sample.ResponseDelivery.ObservedAtMillis || output == sample.ResponseDelivery.Details.LastAcceptedMillis {
			t.Fatal("output pointer aliases an input")
		}
		*output = 1
	}
	assertMillis(t, other.ObservedAtMillis, 200_000)
	assertMillis(t, other.ValidUntilMillis, 245_000)
	assertMillis(t, other.LastPollSuccessMillis, 199_000)
	assertMillis(t, other.LastResponseAcceptedMillis, 198_000)
	if !reflect.DeepEqual(sample, expected) {
		t.Fatal("output mutation changed nested input")
	}
	sample.ControlPlane.Status, sample.ControlPlane.State = "degraded", "backoff"
	sample.ControlPlane.Details.LastErrorMillis = millis(200_000)
	sample.ControlPlane.Details.FailureCategory = text("timeout")
	sample.ControlPlane.Details.NextRetryMillis = millis(205_000)
	got = Observe(facts, sample)
	if got.NextRetryMillis == sample.ControlPlane.Details.NextRetryMillis {
		t.Fatal("retry pointer aliases input")
	}
	*got.NextRetryMillis = 1
	assertMillis(t, sample.ControlPlane.Details.NextRetryMillis, 205_000)
}

func TestObserveValidityUsesSnapshotAndSuccess(t *testing.T) {
	c, s := fixture()
	s.ControlPlane.ObservedAtMillis = millis(155_000)
	s.ControlPlane.Details.LastSuccessMillis = millis(154_000)
	s.ControlPlane.Details.LastAttemptMillis = millis(154_000)
	got := Observe(c, s)
	assertState(t, got, StateRecentTransport, reasonRecentPollSuccess)
	assertMillis(t, got.ValidUntilMillis, 244_000)
	c.NowMillis = 244_001
	got = Observe(c, s)
	assertState(t, got, StateUnobserved, reasonStalePollSuccess)
	assertMillis(t, got.LastPollSuccessMillis, 154_000)

	c, s = fixture()
	s.ResponseDelivery = deliveryFixture()
	s.ResponseDelivery.ObservedAtMillis = millis(155_000)
	s.ResponseDelivery.Details.LastAcceptedMillis = millis(154_000)
	got = Observe(c, s)
	assertMillis(t, got.ValidUntilMillis, 245_000)
	c.NowMillis++
	got = Observe(c, s)
	assertState(t, got, StateRecentTransport, reasonRecentPollSuccess)
	assertMillis(t, got.LastResponseAcceptedMillis, 154_000)
	assertMillis(t, got.ValidUntilMillis, 245_000)
}

// Producer observed_at is a transition timestamp; snapshot_at is refreshed on
// every passive read. These values reproduce that distinction without IO.
func TestObserveProducerTransitions(t *testing.T) {
	t.Run("recent success survives an old transition", func(t *testing.T) {
		c, s := fixture()
		s.ControlPlane.ObservedAtMillis = millis(150_000)
		s.ControlPlane.Details.LastAttemptMillis = millis(150_000)
		s.ControlPlane.Details.LastSuccessMillis = millis(130_000)
		got := Observe(c, s)
		assertState(t, got, StateRecentTransport, reasonRecentPollSuccess)
		assertMillis(t, got.ValidUntilMillis, 220_000)
	})
	t.Run("first long poll has unknown health status while checking", func(t *testing.T) {
		c, s := fixture()
		s.ControlPlane.Status, s.ControlPlane.State = "unknown", "polling"
		s.ControlPlane.ObservedAtMillis = millis(140_000)
		s.ControlPlane.Details.LastAttemptMillis = millis(140_000)
		s.ControlPlane.Details.LastSuccessMillis = nil
		s.ControlPlane.Details.CurrentPollAgeSeconds = 60
		s.ControlPlane.Details.DeadlineSeconds = 180
		got := Observe(c, s)
		assertState(t, got, StateChecking, reasonWaitingWithoutSuccess)
		assertMillis(t, got.ValidUntilMillis, 245_000)
	})
	t.Run("unchanged backpressure is not an outage", func(t *testing.T) {
		c, s := fixture()
		s.ControlPlane.Status, s.ControlPlane.State = "unknown", "backpressured"
		s.ControlPlane.ObservedAtMillis = millis(80_000)
		s.ControlPlane.Details.LastSuccessMillis = nil
		got := Observe(c, s)
		assertState(t, got, StateChecking, reasonBackpressuredWithoutSuccess)
	})
	t.Run("idle delivery history does not expire current polling", func(t *testing.T) {
		c, s := fixture()
		s.ResponseDelivery = deliveryFixture()
		s.ResponseDelivery.ObservedAtMillis = millis(80_000)
		s.ResponseDelivery.Details.LastAcceptedMillis = millis(80_000)
		got := Observe(c, s)
		assertState(t, got, StateRecentTransport, reasonRecentPollSuccess)
		assertMillis(t, got.ValidUntilMillis, 245_000)
		assertMillis(t, got.LastResponseAcceptedMillis, 80_000)
	})
}

func TestObserveWaitingDeadlineUsesOriginalAttempt(t *testing.T) {
	for _, tc := range []struct {
		name     string
		now      uint64
		attempt  *uint64
		age      float64
		deadline float64
		reason   Reason
	}{
		{"snapshot read after advertised poll budget", 202_000, millis(199_000), 1, 2, reasonPollDeadlineExceeded},
		{"old poll cannot underreport its age", 200_000, millis(100_000), 1, 60, reasonPollDeadlineExceeded},
		{"missing original attempt", 200_000, nil, 1, 60, reasonPollingMissing},
	} {
		t.Run(tc.name, func(t *testing.T) {
			c, s := fixture()
			c.NowMillis = tc.now
			s.ControlPlane.State = "polling"
			s.ControlPlane.Details.LastSuccessMillis = nil
			s.ControlPlane.Details.LastAttemptMillis = tc.attempt
			s.ControlPlane.Details.CurrentPollAgeSeconds = tc.age
			s.ControlPlane.Details.DeadlineSeconds = tc.deadline
			got := Observe(c, s)
			assertState(t, got, StateUnobserved, tc.reason)
		})
	}
	c, s := fixture()
	s.ControlPlane.State = "polling"
	s.ControlPlane.Details.LastSuccessMillis = nil
	s.ControlPlane.Details.DeadlineSeconds = 2
	s.ControlPlane.Details.CurrentPollAgeSeconds = 1
	got := Observe(c, s)
	assertState(t, got, StateChecking, reasonWaitingWithoutSuccess)
	assertMillis(t, got.ValidUntilMillis, 201_000)
}

func TestOwnerStoppedObservationHasOnlyBoundedPresentationTime(t *testing.T) {
	const now uint64 = 1700000000000
	got := ObserveOwnerStopped(now)
	if got.State != StateStopped || got.Reason != reasonOwnerStopped || got.LocalReady || got.ObservedAtMillis == nil || *got.ObservedAtMillis != now || got.ValidUntilMillis == nil || *got.ValidUntilMillis != now+45000 || got.LastPollSuccessMillis != nil || got.LastResponseAcceptedMillis != nil || got.NextRetryMillis != nil {
		t.Fatalf("unexpected stopped presentation: %+v", got)
	}
	*got.ObservedAtMillis = 1
	if other := ObserveOwnerStopped(now); other.ObservedAtMillis == nil || *other.ObservedAtMillis != now {
		t.Fatal("observation shares mutable time")
	}
	for _, now := range []uint64{0, 1 << 53, (1<<53 - 1) - 44999} {
		got := ObserveOwnerStopped(now)
		if got.State != StateUnobserved || got.ObservedAtMillis != nil || got.ValidUntilMillis != nil || got.LocalReady {
			t.Fatalf("invalid clock %d retained stop: %+v", now, got)
		}
	}
}
