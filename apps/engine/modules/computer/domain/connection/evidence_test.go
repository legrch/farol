package connection

import (
	"math"
	"strings"
	"testing"
)

func TestObserveInvalidNumbersAndTimes(t *testing.T) {
	type mutation struct {
		name   string
		change func(*Sample)
	}
	tests := []mutation{}
	seconds := []struct {
		name  string
		field func(*ControlPlaneDetails) *float64
	}{
		{"poll age", func(d *ControlPlaneDetails) *float64 { return &d.CurrentPollAgeSeconds }},
		{"configured wait", func(d *ControlPlaneDetails) *float64 { return &d.ConfiguredWaitSeconds }},
		{"effective wait", func(d *ControlPlaneDetails) *float64 { return &d.EffectiveWaitSeconds }},
		{"deadline", func(d *ControlPlaneDetails) *float64 { return &d.DeadlineSeconds }},
	}
	for _, field := range seconds {
		for _, number := range []struct {
			name  string
			value float64
		}{
			{"negative", -1}, {"NaN", math.NaN()}, {"infinite", math.Inf(1)}, {"negative infinite", math.Inf(-1)},
			{"outside safe milliseconds", float64(1<<53)/1000 + 1},
		} {
			tests = append(tests, mutation{field.name + " " + number.name, func(s *Sample) { *field.field(s.ControlPlane.Details) = number.value }})
		}
	}
	counters := []struct {
		name  string
		field func(*Sample) *uint64
	}{
		{"consecutive failures", func(s *Sample) *uint64 { return &s.ControlPlane.Details.ConsecutiveFailures }},
		{"in progress", func(s *Sample) *uint64 { return &s.ResponseDelivery.Details.InProgress }},
		{"attempts", func(s *Sample) *uint64 { return &s.ResponseDelivery.Details.Attempts }},
		{"retries", func(s *Sample) *uint64 { return &s.ResponseDelivery.Details.Retries }},
		{"accepted", func(s *Sample) *uint64 { return &s.ResponseDelivery.Details.Accepted }},
		{"completed", func(s *Sample) *uint64 { return &s.ResponseDelivery.Details.Completed }},
		{"terminal failures", func(s *Sample) *uint64 { return &s.ResponseDelivery.Details.TerminalFailures }},
	}
	for _, field := range counters {
		for _, value := range []uint64{1 << 53, math.MaxUint64} {
			tests = append(tests, mutation{field.name + " unsafe", func(s *Sample) { *field.field(s) = value }})
		}
	}
	past := []struct {
		name  string
		field func(*Sample) **uint64
	}{
		{"poll observation", func(s *Sample) **uint64 { return &s.ControlPlane.ObservedAtMillis }},
		{"attempt", func(s *Sample) **uint64 { return &s.ControlPlane.Details.LastAttemptMillis }},
		{"success", func(s *Sample) **uint64 { return &s.ControlPlane.Details.LastSuccessMillis }},
		{"error", func(s *Sample) **uint64 { return &s.ControlPlane.Details.LastErrorMillis }},
		{"response observation", func(s *Sample) **uint64 { return &s.ResponseDelivery.ObservedAtMillis }},
		{"response accepted", func(s *Sample) **uint64 { return &s.ResponseDelivery.Details.LastAcceptedMillis }},
		{"response completed", func(s *Sample) **uint64 { return &s.ResponseDelivery.Details.LastCompletedMillis }},
		{"response failure", func(s *Sample) **uint64 { return &s.ResponseDelivery.Details.LastFailureMillis }},
	}
	for _, field := range past {
		for _, number := range []struct {
			name  string
			value uint64
		}{
			{"zero", 0}, {"before start", 999}, {"future", 200_001}, {"unsafe", 1 << 53}, {"overflow", math.MaxUint64},
		} {
			tests = append(tests, mutation{field.name + " " + number.name, func(s *Sample) { *field.field(s) = millis(number.value) }})
		}
	}
	for _, number := range []uint64{0, 99, 600, math.MaxUint64} {
		tests = append(tests,
			mutation{"invalid poll HTTP status", func(s *Sample) { s.ControlPlane.Details.HTTPStatus = millis(number) }},
			mutation{"invalid response HTTP status", func(s *Sample) {
				s.ResponseDelivery.Details.HTTPStatus = millis(number)
			}},
		)
	}
	for _, number := range []uint64{0, 1 << 53, math.MaxUint64} {
		tests = append(tests, mutation{"invalid planned retry", func(s *Sample) {
			s.ControlPlane.Details.NextRetryMillis = millis(number)
		}})
	}
	tests = append(tests,
		mutation{"zero polling deadline", func(s *Sample) {
			s.ControlPlane.State = "polling"
			s.ControlPlane.Details.DeadlineSeconds = 0
		}},
		mutation{"poll older than attempt", func(s *Sample) {
			s.ControlPlane.State = "polling"
			s.ControlPlane.Details.CurrentPollAgeSeconds = 2
		}},
		mutation{"poll older than runtime", func(s *Sample) {
			s.ControlPlane.State = "polling"
			s.ControlPlane.Details.LastAttemptMillis = nil
			s.ControlPlane.Details.CurrentPollAgeSeconds = 200
		}},
	)
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			facts, sample := fixture()
			sample.ResponseDelivery = deliveryFixture()
			test.change(sample)
			got := Observe(facts, sample)
			assertState(t, got, StateUnobserved, reasonInvalidEvidence)
			assertNoFacts(t, got)
		})
	}
}

func TestObserveSafeNumericEdges(t *testing.T) {
	facts, sample := fixture()
	facts.ExpectedInstanceID = strings.Repeat("A", 128)
	sample.RuntimeInstanceID = facts.ExpectedInstanceID
	sample.ResponseDelivery = deliveryFixture()
	details := sample.ResponseDelivery.Details
	details.InProgress, details.Attempts, details.Retries = maxSafeInteger, maxSafeInteger, maxSafeInteger
	details.Accepted, details.Completed, details.TerminalFailures = maxSafeInteger, maxSafeInteger, maxSafeInteger
	sample.ControlPlane.Details.ConfiguredWaitSeconds = float64(maxSafeInteger) / 1000
	sample.ControlPlane.Details.EffectiveWaitSeconds = 0.001
	got := Observe(facts, sample)
	assertState(t, got, StateRecentTransport, reasonRecentPollSuccess)
	assertMillis(t, got.LastResponseAcceptedMillis, 198_000)
	for _, now := range []uint64{maxSafeInteger, maxSafeInteger - 45_000} {
		facts, sample := fixture()
		facts.NowMillis, sample.SnapshotAtMillis = now, now
		sample.ControlPlane.ObservedAtMillis = millis(now)
		sample.ControlPlane.Details.LastSuccessMillis = millis(now)
		got := Observe(facts, sample)
		assertState(t, got, StateUnobserved, reasonTimestampOverflow)
		assertNoFacts(t, got)
	}
}

func TestObserveResponseAcceptanceIsHistorical(t *testing.T) {
	tests := []struct {
		name     string
		change   func(*Sample)
		accepted bool
	}{
		{"actual acceptance", func(_ *Sample) {}, true},
		{"historical acceptance with current delivery failure", func(s *Sample) {
			s.ResponseDelivery.Status = "degraded"
			s.ResponseDelivery.Details.FailureCategory = text("network_error")
		}, true},
		{"forward compatible state", func(s *Sample) { s.ResponseDelivery.State = "future_state" }, true},
		{"missing component", func(s *Sample) { s.ResponseDelivery = nil }, false},
		{"missing details", func(s *Sample) { s.ResponseDelivery.Details = nil }, false},
		{"missing observation", func(s *Sample) { s.ResponseDelivery.ObservedAtMillis = nil }, false},
		{"old transition retains history", func(s *Sample) { s.ResponseDelivery.ObservedAtMillis = millis(154_999) }, true},
		{"component limited", func(s *Sample) { s.ResponseDelivery.Limited = true }, false},
		{"runtime limited", func(s *Sample) { s.RuntimeLimited = true }, false},
		{"truncated", func(s *Sample) { s.Truncated = true }, false},
		{"unknown status", func(s *Sample) { s.ResponseDelivery.Status = "unknown" }, false},
		{"disabled status", func(s *Sample) { s.ResponseDelivery.Status = "disabled" }, false},
		{"unsupported status", func(s *Sample) { s.ResponseDelivery.Status = "raw error" }, false},
		{"hostile state", func(s *Sample) { s.ResponseDelivery.State = "raw\nerror" }, false},
		{"hostile disposition", func(s *Sample) { s.ResponseDelivery.Details.Disposition = "raw\nerror" }, false},
		{"long disposition", func(s *Sample) { s.ResponseDelivery.Details.Disposition = strings.Repeat("a", 33) }, false},
		{"unsupported category", func(s *Sample) {
			s.ResponseDelivery.Details.FailureCategory = text("raw-error")
		}, false},
		{"missing acceptance time", func(s *Sample) { s.ResponseDelivery.Details.LastAcceptedMillis = nil }, false},
		{"uploading alone", func(s *Sample) {
			s.ResponseDelivery.State = "uploading"
			s.ResponseDelivery.Details.Accepted = 0
			s.ResponseDelivery.Details.LastAcceptedMillis = nil
			s.ResponseDelivery.Details.InProgress = 1
		}, false},
		{"benign completed 404 alone", func(s *Sample) {
			d := s.ResponseDelivery.Details
			s.ResponseDelivery.State = "completed"
			d.Accepted, d.Completed, d.LastAcceptedMillis = 0, 1, nil
			d.LastCompletedMillis, d.HTTPStatus, d.Disposition = millis(199_000), millis(404), "completed"
		}, false},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			facts, sample := fixture()
			sample.ResponseDelivery = deliveryFixture()
			test.change(sample)
			got := Observe(facts, sample)
			if test.accepted {
				assertMillis(t, got.LastResponseAcceptedMillis, 198_000)
			} else if got.LastResponseAcceptedMillis != nil {
				t.Fatal("unqualified upload acceptance retained")
			}
			if got.State == StateRecentTransport && got.LastPollSuccessMillis == nil {
				t.Fatal("response acceptance substituted for polling")
			}
		})
	}
	facts, sample := fixture()
	sample.ControlPlane.Details.LastSuccessMillis = nil
	sample.ResponseDelivery = deliveryFixture()
	got := Observe(facts, sample)
	assertState(t, got, StateUnobserved, reasonNoPollSuccess)
	assertMillis(t, got.LastResponseAcceptedMillis, 198_000)
	if got.LastPollSuccessMillis != nil {
		t.Fatal("response acceptance made transport positive")
	}
}

func TestObserveNextRetryIsOnlyReportedPlan(t *testing.T) {
	for _, planned := range []uint64{199_999, 200_000, 205_000} {
		facts, sample := fixture()
		poll := sample.ControlPlane
		poll.Status, poll.State = "degraded", "backoff"
		poll.Details.LastErrorMillis = millis(200_000)
		poll.Details.FailureCategory = text("http_error")
		poll.Details.HTTPStatus = millis(503)
		poll.Details.NextRetryMillis = millis(planned)
		got := Observe(facts, sample)
		assertState(t, got, StateUnavailable, reasonHTTPUnavailable)
		if planned >= facts.NowMillis {
			assertMillis(t, got.NextRetryMillis, planned)
		} else if got.NextRetryMillis != nil {
			t.Fatal("past retry plan retained")
		}
	}
	facts, sample := fixture()
	sample.ControlPlane.Details.NextRetryMillis = millis(205_000)
	got := Observe(facts, sample)
	if got.NextRetryMillis != nil {
		t.Fatal("success fabricated a retry branch")
	}
	sample.ControlPlane.Status = "degraded"
	got = Observe(facts, sample)
	if got.NextRetryMillis != nil {
		t.Fatal("undated failure outside backoff retained retry")
	}
	sample.ControlPlane.State = "backoff"
	got = Observe(facts, sample)
	assertState(t, got, StateUnobserved, reasonFailureUnobserved)
	assertMillis(t, got.NextRetryMillis, 205_000)
}

// The producer captures snapshot_at before reading component locks. These value
// fixtures model later transitions without executing the producer or any IO.
func TestObserveProducerTimestampBounds(t *testing.T) {
	fields := []struct {
		name   string
		field  func(*Sample) **uint64
		state  State
		reason Reason
	}{
		{"poll observation", func(s *Sample) **uint64 { return &s.ControlPlane.ObservedAtMillis }, StateRecentTransport, reasonRecentPollSuccess},
		{"poll attempt", func(s *Sample) **uint64 { return &s.ControlPlane.Details.LastAttemptMillis }, StateRecentTransport, reasonRecentPollSuccess},
		{"poll success", func(s *Sample) **uint64 { return &s.ControlPlane.Details.LastSuccessMillis }, StateRecentTransport, reasonRecentPollSuccess},
		{"poll error", func(s *Sample) **uint64 {
			s.ControlPlane.Status = "degraded"
			s.ControlPlane.Details.ConsecutiveFailures = 1
			return &s.ControlPlane.Details.LastErrorMillis
		}, StateUnobserved, reasonFailureUnobserved},
		{"delivery observation", func(s *Sample) **uint64 { return &s.ResponseDelivery.ObservedAtMillis }, StateRecentTransport, reasonRecentPollSuccess},
		{"delivery accepted", func(s *Sample) **uint64 { return &s.ResponseDelivery.Details.LastAcceptedMillis }, StateRecentTransport, reasonRecentPollSuccess},
		{"delivery completed", func(s *Sample) **uint64 { return &s.ResponseDelivery.Details.LastCompletedMillis }, StateRecentTransport, reasonRecentPollSuccess},
		{"delivery failure", func(s *Sample) **uint64 { return &s.ResponseDelivery.Details.LastFailureMillis }, StateRecentTransport, reasonRecentPollSuccess},
	}
	for _, field := range fields {
		for _, bound := range []struct {
			name  string
			value uint64
			valid bool
		}{
			{"at snapshot", 200_000, true},
			{"after snapshot before consumer", 200_002, true},
			{"at consumer", 200_005, true},
			{"after consumer", 200_006, false},
			{"before runtime start", 999, false},
		} {
			t.Run(field.name+"/"+bound.name, func(t *testing.T) {
				c, s := fixture()
				c.NowMillis = 200_005
				s.ResponseDelivery = deliveryFixture()
				*field.field(s) = millis(bound.value)
				got := Observe(c, s)
				if !bound.valid {
					assertState(t, got, StateUnobserved, reasonInvalidEvidence)
					assertNoFacts(t, got)
					return
				}
				assertState(t, got, field.state, field.reason)
				assertMillis(t, got.ObservedAtMillis, 200_000)
				assertMillis(t, got.ValidUntilMillis, 245_000)
			})
		}
	}
}

func TestObserveProducerDeliveryAfterSnapshot(t *testing.T) {
	for _, disposition := range []string{"accepted", "completed", "failed"} {
		t.Run(disposition, func(t *testing.T) {
			c, s := fixture()
			c.NowMillis = 200_005
			s.ResponseDelivery = deliveryFixture()
			delivery := s.ResponseDelivery
			delivery.State = disposition
			delivery.ObservedAtMillis = millis(200_002)
			delivery.Details.Disposition = disposition
			delivery.Details.LastCompletedMillis = millis(200_002)
			accepted := uint64(198_000)
			switch disposition {
			case "accepted":
				accepted = 200_002
				delivery.Details.LastAcceptedMillis = millis(accepted)
				delivery.Details.Completed = 1
			case "completed":
				delivery.Details.Completed = 1
			case "failed":
				delivery.Status = "degraded"
				delivery.Details.TerminalFailures = 1
				delivery.Details.LastFailureMillis = millis(200_002)
				delivery.Details.FailureCategory = text("network_error")
			}
			got := Observe(c, s)
			assertState(t, got, StateRecentTransport, reasonRecentPollSuccess)
			assertMillis(t, got.LastPollSuccessMillis, 199_000)
			assertMillis(t, got.LastResponseAcceptedMillis, accepted)
			assertMillis(t, got.ValidUntilMillis, 245_000)
		})
	}
}

func TestObserveProducerConcurrentPollAge(t *testing.T) {
	for _, tc := range []struct {
		name     string
		attempt  uint64
		age      float64
		deadline float64
		state    State
		reason   Reason
	}{
		{"existing attempt rounding", 199_000, 1.001, 60, StateChecking, reasonWaitingWithoutSuccess},
		{"existing attempt excessive age", 199_000, 1.001001, 60, StateUnobserved, reasonInvalidEvidence},
		{"consumer transit does not increase producer age", 199_000, 1.005, 60, StateUnobserved, reasonInvalidEvidence},
		{"same millisecond rounding", 200_000, 0.0009, 60, StateChecking, reasonWaitingWithoutSuccess},
		{"same millisecond excessive age", 200_000, 0.001001, 60, StateUnobserved, reasonInvalidEvidence},
		{"concurrent attempt has zero age", 200_002, 0, 60, StateChecking, reasonWaitingWithoutSuccess},
		{"concurrent attempt cannot have positive age", 200_002, 0.000001, 60, StateUnobserved, reasonInvalidEvidence},
		{"concurrent attempt cannot underflow age", 200_002, 60, 60, StateUnobserved, reasonInvalidEvidence},
		{"attempt at consumer has zero age", 200_005, 0, 60, StateChecking, reasonWaitingWithoutSuccess},
		{"attempt after consumer", 200_006, 0, 60, StateUnobserved, reasonInvalidEvidence},
		{"deadline still uses original attempt", 200_002, 0, 0.002, StateUnobserved, reasonPollDeadlineExceeded},
	} {
		t.Run(tc.name, func(t *testing.T) {
			c, s := fixture()
			c.NowMillis = 200_005
			poll := s.ControlPlane
			poll.Status, poll.State = "unknown", "polling"
			poll.ObservedAtMillis = millis(tc.attempt)
			poll.Details.LastAttemptMillis = millis(tc.attempt)
			poll.Details.LastSuccessMillis = nil
			poll.Details.CurrentPollAgeSeconds = tc.age
			poll.Details.DeadlineSeconds = tc.deadline
			got := Observe(c, s)
			assertState(t, got, tc.state, tc.reason)
			if tc.reason == reasonInvalidEvidence {
				assertNoFacts(t, got)
			} else if tc.state == StateChecking {
				assertMillis(t, got.ValidUntilMillis, min(uint64(245_000), tc.attempt+uint64(math.Ceil(tc.deadline*1000))))
			} else {
				assertMillis(t, got.ValidUntilMillis, 245_000)
			}
		})
	}
}

func TestEvidenceValuePredicates(t *testing.T) {
	sample := &Sample{RuntimeStartedAtMillis: 10}
	for _, test := range []struct {
		name string
		got  bool
		want bool
	}{
		{"timestamp zero", timestamp(0), false},
		{"timestamp first", timestamp(1), true},
		{"timestamp last safe", timestamp(maxSafeInteger), true},
		{"timestamp unsafe", timestamp(maxSafeInteger + 1), false},
		{"optional absent", optionalTimestamp(nil), true},
		{"optional zero", optionalTimestamp(millis(0)), false},
		{"past absent", pastTimestamp(nil, sample, 20), true},
		{"past before start", pastTimestamp(millis(9), sample, 20), false},
		{"past at start", pastTimestamp(millis(10), sample, 20), true},
		{"past at now", pastTimestamp(millis(20), sample, 20), true},
		{"past after now", pastTimestamp(millis(21), sample, 20), false},
		{"seconds zero", finiteSeconds(0), true},
		{"seconds negative", finiteSeconds(-1), false},
		{"seconds NaN", finiteSeconds(math.NaN()), false},
		{"seconds infinite", finiteSeconds(math.Inf(1)), false},
		{"seconds unsafe", finiteSeconds(float64(maxSafeInteger)), false},
		{"status absent", httpStatus(nil), true},
		{"status low", httpStatus(millis(99)), false},
		{"status first", httpStatus(millis(100)), true},
		{"status last", httpStatus(millis(599)), true},
		{"status high", httpStatus(millis(600)), false},
		{"identifier", identifier("aZ0_-", 5), true},
		{"identifier empty", identifier("", 5), false},
		{"identifier long", identifier("abcdef", 5), false},
		{"identifier byte", identifier("a.b", 5), false},
		{"lifecycle starting", knownLifecycle("starting"), true},
		{"lifecycle running", knownLifecycle("running"), true},
		{"lifecycle draining", knownLifecycle("draining"), true},
		{"lifecycle other", knownLifecycle("stopped"), false},
		{"polling starting", knownPollingState("starting"), true},
		{"polling polling", knownPollingState("polling"), true},
		{"polling idle", knownPollingState("idle"), true},
		{"polling backoff", knownPollingState("backoff"), true},
		{"polling backpressured", knownPollingState("backpressured"), true},
		{"polling stopped", knownPollingState("stopped"), true},
		{"polling other", knownPollingState("running"), false},
	} {
		if test.got != test.want {
			t.Errorf("%s = %v", test.name, test.got)
		}
	}
}

func TestAddStaysSafe(t *testing.T) {
	for _, test := range []struct {
		value uint64
		delta uint64
		sum   uint64
		ok    bool
	}{
		{1, 2, 3, true},
		{maxSafeInteger - 1, 1, maxSafeInteger, true},
		{maxSafeInteger, 1, 0, false},
		{maxSafeInteger + 1, 0, 0, false},
		{1, math.MaxUint64, 0, false},
	} {
		if sum, ok := add(test.value, test.delta); sum != test.sum || ok != test.ok {
			t.Errorf("add(%d, %d) = %d, %v", test.value, test.delta, sum, ok)
		}
	}
}

func TestNextRetry(t *testing.T) {
	facts := Facts{NowMillis: 10}
	if nextRetry(facts, &ControlPlaneDetails{}) != nil || nextRetry(facts, &ControlPlaneDetails{NextRetryMillis: millis(9)}) != nil {
		t.Fatal("absent or past plan reported")
	}
	planned := millis(10)
	if got := nextRetry(facts, &ControlPlaneDetails{NextRetryMillis: planned}); got == nil || got == planned || *got != 10 {
		t.Fatalf("plan = %v", got)
	}
}
