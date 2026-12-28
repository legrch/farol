package tunnel

import (
	"strings"
	"testing"

	"github.com/legrch/farol/apps/engine/modules/computer/app/ports/client"
	service "github.com/legrch/farol/apps/engine/modules/computer/app/services/tunnel"
	"github.com/legrch/farol/apps/engine/modules/computer/domain"
)

func healthOf(t *testing.T, read *client.TunnelHealth, want string) {
	t.Helper()
	answers(t, call(t, &recorder{observed: service.ObserveResult{Health: read}}, observing, `{"health":true}`), `{`+still+want+`}`)
}

func TestHealthKeepsOnlyASnapshotTheWireAdmits(t *testing.T) {
	observed, status, failed := uint64(12), uint64(503), "timeout"
	read := &client.TunnelHealth{RuntimeGeneration: "generation", ExpectedInstanceID: "instance-A", Snapshot: &domain.ConnectionHealthSnapshot{
		SnapshotAtMillis: 20, RuntimeInstanceID: "instance-A", RuntimeStartedAtMillis: 10, RuntimeLifecycle: "running", Live: true,
		ControlPlane: &domain.ControlPlaneHealth{Status: "ok", State: "polling", ObservedAtMillis: &observed,
			Details: &domain.ControlPlaneHealthDetails{LastAttemptMillis: &observed, LastSuccessMillis: &observed, LastErrorMillis: &observed, NextRetryMillis: &observed,
				ConsecutiveFailures: 4, CurrentPollAgeSeconds: 60, ConfiguredWaitSeconds: 0.000000001, EffectiveWaitSeconds: 1.5, FailureCategory: &failed, HTTPStatus: &status}},
		ResponseDelivery: &domain.ResponseDeliveryHealth{Status: "ok", State: "idle", Limited: true, ObservedAtMillis: &observed,
			Details: &domain.ResponseDeliveryHealthDetails{InProgress: 1, Attempts: 2, Retries: 3, Accepted: 4, Completed: 5, TerminalFailures: 6,
				LastAcceptedMillis: &observed, LastCompletedMillis: &observed, LastFailureMillis: &observed, Disposition: "accepted", FailureCategory: &failed, HTTPStatus: &status}},
	}}
	const instance = `,"health":{"runtimeGeneration":"generation","expectedInstanceId":"instance-A"`
	healthOf(t, read, instance+`,"snapshot":{"snapshotAtMillis":"20","runtimeInstanceId":"instance-A","runtimeStartedAtMillis":"10","runtimeLifecycle":"running",`+
		`"runtimeLimited":false,"live":true,"ready":false,"truncated":false,`+
		`"controlPlane":{"status":"ok","state":"polling","limited":false,"observedAtMillis":"12","details":{"lastAttemptMillis":"12","lastSuccessMillis":"12",`+
		`"lastErrorMillis":"12","nextRetryMillis":"12","consecutiveFailures":"4","currentPollAgeSeconds":"60","configuredWaitSeconds":"0.000000001",`+
		`"effectiveWaitSeconds":"1.5","deadlineSeconds":"0","failureCategory":"timeout","httpStatus":503}},`+
		`"responseDelivery":{"status":"ok","state":"idle","limited":true,"observedAtMillis":"12","details":{"inProgress":"1","attempts":"2","retries":"3",`+
		`"accepted":"4","completed":"5","terminalFailures":"6","lastAcceptedMillis":"12","lastCompletedMillis":"12","lastFailureMillis":"12",`+
		`"disposition":"accepted","failureCategory":"timeout","httpStatus":503}}}}`)
	for name, spoil := range map[string]func(*domain.ConnectionHealthSnapshot){
		"a lifecycle":       func(s *domain.ConnectionHealthSnapshot) { s.RuntimeLifecycle = "unnamed" },
		"an instance":       func(s *domain.ConnectionHealthSnapshot) { s.RuntimeInstanceID = strings.Repeat("a", 129) },
		"a negative second": func(s *domain.ConnectionHealthSnapshot) { s.ControlPlane.Details.DeadlineSeconds = -1 },
		"a disposition":     func(s *domain.ConnectionHealthSnapshot) { s.ResponseDelivery.Details.Disposition = "" },
	} {
		t.Run(name, func(t *testing.T) {
			spoiled, control, delivery := *read.Snapshot, *read.Snapshot.ControlPlane, *read.Snapshot.ResponseDelivery
			controlled, delivered := *control.Details, *delivery.Details
			control.Details, delivery.Details = &controlled, &delivered
			spoiled.ControlPlane, spoiled.ResponseDelivery = &control, &delivery
			spoil(&spoiled)
			healthOf(t, &client.TunnelHealth{RuntimeGeneration: "generation", ExpectedInstanceID: "instance-A", Snapshot: &spoiled}, instance+`}`)
		})
	}
	healthOf(t, &client.TunnelHealth{RuntimeGeneration: "generation", ExpectedInstanceID: "instance-A"}, instance+`}`)
	// An absent read has no value.
	healthOf(t, nil, ``)
}

func TestPollingIsSpelledWithWhatWasReported(t *testing.T) {
	count := uint64(3)
	for want, read := range map[string]*client.TunnelPolling{
		``: nil,
		`,"polling":{"runtimeGeneration":"g","samples":{"errors":"3"}}`:                                      {RuntimeGeneration: "g", Errors: &count},
		`,"polling":{"runtimeGeneration":"g","samples":{"cycles":"3","errors":"3","lastSuccessMillis":"3"}}`: {RuntimeGeneration: "g", Cycles: &count, Errors: &count, LastSuccessMillis: &count},
	} {
		answers(t, call(t, &recorder{observed: service.ObserveResult{Polling: read}}, observing, `{"polling":true}`), `{`+still+want+`}`)
	}
}
