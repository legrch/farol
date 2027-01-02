package connection

import (
	"reflect"
	"testing"
)

func TestObserveLatestFailure(t *testing.T) {
	tests := []struct {
		name     string
		category *string
		http     *uint64
		state    State
		reason   Reason
	}{
		{"401", text("http_error"), millis(401), StateActionRequired, reasonAuthorizationRequired},
		{"403", text("http_error"), millis(403), StateActionRequired, reasonAuthorizationRequired},
		{"429", text("http_error"), millis(429), StateUnavailable, reasonHTTPUnavailable},
		{"503", text("http_error"), millis(503), StateUnavailable, reasonHTTPUnavailable},
		{"504", text("http_error"), millis(504), StateUnavailable, reasonHTTPUnavailable},
		{"599", text("http_error"), millis(599), StateUnavailable, reasonHTTPUnavailable},
		{"dated auth status without category", nil, millis(401), StateActionRequired, reasonAuthorizationRequired},
		{"timeout", text("timeout"), nil, StateUnavailable, reasonTransportUnavailable},
		{"network", text("network_error"), nil, StateUnavailable, reasonTransportUnavailable},
		{"canceled", text("canceled"), nil, StateChecking, reasonFailureCanceled},
		{"canceled with older HTTP detail", text("canceled"), millis(503), StateChecking, reasonFailureCanceled},
		{"request error", text("request_error"), nil, StateUnobserved, reasonRequestUnobserved},
		{"unknown category", text("raw-provider-error"), millis(503), StateUnobserved, reasonFailureUnobserved},
		{"a tunnel the server does not know", text("http_error"), millis(404), StateActionRequired, reasonAuthorizationRequired},
		// A refusal whose cause Farol does not know never reads as connected.
		{"unclassified HTTP", text("http_error"), millis(418), StateUnavailable, reasonFailureUnobserved},
		{"a bad request", text("http_error"), millis(400), StateUnavailable, reasonFailureUnobserved},
		{"a refusal without category", nil, millis(409), StateUnavailable, reasonFailureUnobserved},
		{"no failure detail", nil, nil, StateUnobserved, reasonFailureUnobserved},
		{"HTTP 200 is not connected", text("http_error"), millis(200), StateUnobserved, reasonFailureUnobserved},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			facts, sample := fixture()
			poll := sample.ControlPlane
			poll.Status, poll.State = "degraded", "backoff"
			poll.Details.LastErrorMillis = millis(199_000) // Equality makes the failure latest.
			poll.Details.ConsecutiveFailures = 1
			poll.Details.FailureCategory, poll.Details.HTTPStatus = test.category, test.http
			got := Observe(facts, sample)
			assertState(t, got, test.state, test.reason)
			if !reflect.DeepEqual(got.LastPollSuccessMillis, poll.Details.LastSuccessMillis) || got.NextRetryMillis != nil || !got.LocalReady {
				t.Fatalf("failure qualification = %+v", got)
			}
		})
	}
	for _, change := range []func(*ControlPlane){
		func(p *ControlPlane) { p.Status = "degraded" },
		func(p *ControlPlane) { p.State = "backoff" },
		func(p *ControlPlane) { p.Details.ConsecutiveFailures = 1 },
		func(p *ControlPlane) { p.Details.FailureCategory = text("timeout") },
		func(p *ControlPlane) { p.Details.HTTPStatus = millis(503) },
	} {
		facts, sample := fixture()
		change(sample.ControlPlane)
		got := Observe(facts, sample)
		assertState(t, got, StateUnobserved, reasonFailureUnobserved)
	}
}

// Current failure fields are cleared together by the pinned producer's
// Succeeded transition. Wall-clock order alone cannot prove that transition.
func TestObserveOutstandingFailureSurvivesClockReordering(t *testing.T) {
	tests := []struct {
		name     string
		category string
		http     *uint64
		state    State
		reason   Reason
	}{
		{"authorization", "http_error", millis(401), StateActionRequired, reasonAuthorizationRequired},
		{"forbidden", "http_error", millis(403), StateActionRequired, reasonAuthorizationRequired},
		{"HTTP unavailable", "http_error", millis(503), StateUnavailable, reasonHTTPUnavailable},
		{"network", "network_error", nil, StateUnavailable, reasonTransportUnavailable},
		{"timeout", "timeout", nil, StateUnavailable, reasonTransportUnavailable},
		{"canceled", "canceled", nil, StateChecking, reasonFailureCanceled},
		{"request", "request_error", nil, StateUnobserved, reasonRequestUnobserved},
		{"unsupported", "unsupported", nil, StateUnobserved, reasonFailureUnobserved},
	}
	for _, test := range tests {
		for _, state := range []string{"backoff", "polling", "backpressured"} {
			t.Run(test.name+"/"+state, func(t *testing.T) {
				facts, sample := fixture()
				poll := sample.ControlPlane
				poll.Status, poll.State = "degraded", state
				poll.Details.LastErrorMillis = millis(198_900)
				poll.Details.ConsecutiveFailures = 1
				poll.Details.FailureCategory = text(test.category)
				poll.Details.HTTPStatus = test.http
				poll.Details.NextRetryMillis = millis(205_000)
				got := Observe(facts, sample)
				assertState(t, got, test.state, test.reason)
				assertMillis(t, got.LastPollSuccessMillis, 199_000)
				assertMillis(t, got.ValidUntilMillis, 245_000)
				if test.state == StateUnavailable || state == "backoff" {
					assertMillis(t, got.NextRetryMillis, 205_000)
				} else if got.NextRetryMillis != nil {
					t.Fatal("invented retry outside a reported failure plan")
				}
			})
		}
	}
	for _, test := range []struct {
		name   string
		change func(*ControlPlane)
	}{
		{"degraded", func(p *ControlPlane) { p.Status = "degraded" }},
		{"backoff", func(p *ControlPlane) { p.State = "backoff" }},
		{"failures", func(p *ControlPlane) { p.Details.ConsecutiveFailures = 1 }},
		{"category", func(p *ControlPlane) { p.Details.FailureCategory = text("request_error") }},
		{"HTTP", func(p *ControlPlane) { p.Details.HTTPStatus = millis(404) }},
	} {
		t.Run("conflicting current evidence/"+test.name, func(t *testing.T) {
			facts, sample := fixture()
			sample.ControlPlane.Details.LastErrorMillis = millis(198_900)
			test.change(sample.ControlPlane)
			got := Observe(facts, sample)
			if got.State == StateRecentTransport {
				t.Fatalf("outstanding failure became positive: %+v", got)
			}
		})
	}
}

func TestObserveClearedFailureRetainsHistoricalError(t *testing.T) {
	for _, lastError := range []uint64{198_900, 199_000, 199_100} {
		for _, state := range []string{"idle", "polling", "backpressured"} {
			facts, sample := fixture()
			sample.ControlPlane.State = state
			sample.ControlPlane.Details.LastErrorMillis = millis(lastError)
			got := Observe(facts, sample)
			assertState(t, got, StateRecentTransport, reasonRecentPollSuccess)
			assertMillis(t, got.LastPollSuccessMillis, 199_000)
			if got.NextRetryMillis != nil {
				t.Fatalf("cleared failure retained a retry: %+v", got)
			}
		}
	}
}

func TestObserveProducerFailureAfterSnapshot(t *testing.T) {
	for _, tc := range []struct {
		name     string
		category string
		http     *uint64
		state    State
		reason   Reason
	}{
		{"401", "http_error", millis(401), StateActionRequired, reasonAuthorizationRequired},
		{"403", "http_error", millis(403), StateActionRequired, reasonAuthorizationRequired},
		{"503", "http_error", millis(503), StateUnavailable, reasonHTTPUnavailable},
		{"timeout", "timeout", nil, StateUnavailable, reasonTransportUnavailable},
		{"network", "network_error", nil, StateUnavailable, reasonTransportUnavailable},
		{"canceled", "canceled", nil, StateChecking, reasonFailureCanceled},
		{"request error", "request_error", nil, StateUnobserved, reasonRequestUnobserved},
	} {
		t.Run(tc.name, func(t *testing.T) {
			c, s := fixture()
			c.NowMillis = 200_005
			poll := s.ControlPlane
			poll.Status, poll.State = "degraded", "backoff"
			poll.ObservedAtMillis = millis(200_002)
			poll.Details.LastErrorMillis = millis(200_002)
			poll.Details.ConsecutiveFailures = 1
			poll.Details.FailureCategory = text(tc.category)
			poll.Details.HTTPStatus = tc.http
			poll.Details.NextRetryMillis = millis(205_000)
			got := Observe(c, s)
			assertState(t, got, tc.state, tc.reason)
			assertMillis(t, got.LastPollSuccessMillis, 199_000)
			assertMillis(t, got.NextRetryMillis, 205_000)
			assertMillis(t, got.ValidUntilMillis, 245_000)
		})
	}
}

func TestClassify(t *testing.T) {
	tests := []struct {
		name     string
		category *string
		http     *uint64
		state    State
		reason   Reason
	}{
		{"nothing reported", nil, nil, StateUnobserved, reasonFailureUnobserved},
		{"unknown category wins over status", text("other"), millis(401), StateUnobserved, reasonFailureUnobserved},
		{"canceled", text("canceled"), millis(401), StateChecking, reasonFailureCanceled},
		{"request error", text("request_error"), millis(503), StateUnobserved, reasonRequestUnobserved},
		{"401", nil, millis(401), StateActionRequired, reasonAuthorizationRequired},
		{"403", nil, millis(403), StateActionRequired, reasonAuthorizationRequired},
		{"404", nil, millis(404), StateActionRequired, reasonAuthorizationRequired},
		{"429", nil, millis(429), StateUnavailable, reasonHTTPUnavailable},
		{"500", nil, millis(500), StateUnavailable, reasonHTTPUnavailable},
		{"status before transport", text("timeout"), millis(503), StateUnavailable, reasonHTTPUnavailable},
		{"timeout", text("timeout"), nil, StateUnavailable, reasonTransportUnavailable},
		{"network", text("network_error"), millis(418), StateUnavailable, reasonTransportUnavailable},
		{"other refusal", text("http_error"), millis(499), StateUnavailable, reasonFailureUnobserved},
		{"not a refusal", text("http_error"), millis(399), StateUnobserved, reasonFailureUnobserved},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			state, reason := classify(&ControlPlane{Details: &ControlPlaneDetails{
				FailureCategory: test.category,
				HTTPStatus:      test.http,
			}})
			if state != test.state || reason != test.reason {
				t.Fatalf("classify = %s/%s, want %s/%s", state, reason, test.state, test.reason)
			}
		})
	}
}

func TestFailureCategory(t *testing.T) {
	for _, value := range []string{"http_error", "timeout", "canceled", "network_error", "request_error"} {
		if !failureCategory(value) {
			t.Errorf("%q refused", value)
		}
	}
	for _, value := range []string{"", "Timeout", "other"} {
		if failureCategory(value) {
			t.Errorf("%q admitted", value)
		}
	}
}
