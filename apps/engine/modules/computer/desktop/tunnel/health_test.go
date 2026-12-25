package tunnel

import (
	"testing"

	"github.com/legrch/farol/apps/engine/modules/computer/app/ports/client"
	"github.com/legrch/farol/apps/engine/modules/computer/domain"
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
