package tunnel

import (
	"reflect"
	"slices"
	"testing"

	"github.com/legrch/farol/apps/engine/modules/computer/app/ports/client"
	"github.com/legrch/farol/apps/engine/modules/computer/app/services/connection"
	"github.com/legrch/farol/apps/engine/modules/computer/domain"
	connector "github.com/legrch/farol/apps/engine/modules/computer/domain/connector"
	wire "github.com/legrch/farol/gen/desktop/v1"
)

func TestHealthKeepsOnlyASnapshotTheWireAdmits(t *testing.T) {
	observed, status := uint64(12), uint64(503)
	read := &client.TunnelHealth{RuntimeGeneration: "generation", ExpectedInstanceID: "instance-A", Snapshot: &domain.ConnectionHealthSnapshot{
		SnapshotAtMillis: 20, RuntimeInstanceID: "instance-A", RuntimeStartedAtMillis: 10, RuntimeLifecycle: "running", Live: true,
		ControlPlane: &domain.ControlPlaneHealth{Status: "ok", State: "polling", ObservedAtMillis: &observed,
			Details: &domain.ControlPlaneHealthDetails{CurrentPollAgeSeconds: 60, ConfiguredWaitSeconds: 0.000000001, EffectiveWaitSeconds: 1.5, HTTPStatus: &status}},
		ResponseDelivery: &domain.ResponseDeliveryHealth{Status: "ok", State: "idle", Details: &domain.ResponseDeliveryHealthDetails{Attempts: 2, Disposition: "accepted"}},
	}}
	got := health(read)
	if got.Snapshot == nil || got.ExpectedInstanceId != "instance-A" {
		t.Fatalf("%+v", got)
	}
	details := got.Snapshot.ControlPlane.Details
	if details.CurrentPollAgeSeconds != "60" || details.ConfiguredWaitSeconds != "0.000000001" || details.EffectiveWaitSeconds != "1.5" ||
		details.DeadlineSeconds != "0" || *details.HttpStatus != 503 || *got.Snapshot.ControlPlane.ObservedAtMillis != "12" ||
		got.Snapshot.ResponseDelivery.Details.Attempts != "2" {
		t.Fatalf("%+v", details)
	}
	read.Snapshot.RuntimeLifecycle = "unnamed"
	if got := health(read); got.Snapshot != nil {
		t.Fatal("an unadmitted snapshot left", got.Snapshot)
	}
	if health(nil) != nil || polling(nil) != nil {
		t.Fatal("an absent read has a value")
	}
	count := uint64(3)
	if got := polling(&client.TunnelPolling{RuntimeGeneration: "g", Errors: &count}); *got.Samples.Errors != "3" || got.Samples.Cycles != nil {
		t.Fatalf("%+v", got)
	}
}

// The owner's check samples nothing it was not admitted to, reads the counters
// of a ready tunnel alone, and answers a refusal by what it is worth.
func TestACheckIsSampledOnceAndJudgedByTheConnectionsOwner(t *testing.T) {
	runtime, asked := "run", true
	check := wire.ComputerTunnelObserve{Ready: &runtime, Polling: &asked}
	count := uint64(3)
	running := client.TunnelState{Running: true, RuntimeGeneration: "run"}
	seen := connector.ObserveTunnel("run", false, false)
	for name, row := range map[string]struct {
		judge        judge
		ready        bool
		status, code string
		calls        []string
		sample       *connector.HealthSample
	}{
		"not admitted": {judge{admit: "CONNECTOR_APP_VERIFICATION_NOT_READY"}, true,
			"refused", "CONNECTOR_APP_VERIFICATION_NOT_READY", []string{}, nil},
		"healthy": {judge{judged: connection.JudgeResult{Evidence: true}}, true,
			"ok", "", []string{"ready", "polling"}, &connector.HealthSample{Runtime: "run", Seen: seen, Ready: true, Polled: "run"}},
		"failed": {judge{judged: connection.JudgeResult{Refused: "CONNECTOR_DOCTOR_FAILED", Evidence: true}}, false,
			"unavailable", "CONNECTOR_DOCTOR_FAILED", []string{"ready"}, &connector.HealthSample{Runtime: "run", Seen: seen}},
		"no evidence": {judge{judged: connection.JudgeResult{Refused: "CONNECTOR_APP_VERIFICATION_STATE_CHANGED"}}, false,
			"refused", "CONNECTOR_APP_VERIFICATION_STATE_CHANGED", []string{"ready"}, &connector.HealthSample{Runtime: "run", Seen: seen}},
	} {
		s := serve(t)
		s.owned()
		*s.judge = row.judge
		s.owner.state, s.owner.ready = running, row.ready
		s.owner.polled = &client.TunnelPolling{RuntimeGeneration: "run", Cycles: &count}
		out := s.call("computer.tunnel.observe", check)
		if out.Status != row.status || out.Code != row.code || !slices.Equal(s.owner.said(), row.calls) || !slices.Equal(s.judge.asked, []string{"run"}) {
			t.Errorf("%s: %s %s after %v of %v", name, out.Status, out.Code, s.owner.said(), s.judge.asked)
		}
		if (row.sample == nil) != (len(s.judge.samples) == 0) || row.sample != nil && !reflect.DeepEqual(s.judge.samples[0], *row.sample) {
			t.Errorf("%s: judged %+v", name, s.judge.samples)
		}
		if row.status != "ok" {
			continue
		}
		got := s.observe(check)
		if !*got.Ready || *got.Verdict != "healthy" || got.Polling.RuntimeGeneration != "run" || *got.Polling.Samples.Cycles != "3" || !got.State.Running {
			t.Errorf("%s: %+v", name, got)
		}
	}
	s := serve(t)
	s.adapter.Judged(nil)
	if out := s.call("computer.tunnel.observe", check); out.Status != "refused" || out.Code != "SETTINGS_UNAVAILABLE" {
		t.Fatal(out)
	}
}
