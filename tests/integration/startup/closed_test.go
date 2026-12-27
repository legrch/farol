//go:build darwin || linux

package startup_test

import (
	"errors"
	"testing"

	"github.com/legrch/farol/apps/engine/boot/container"
	service "github.com/legrch/farol/apps/engine/modules/release/app/services/delivery"
	"github.com/legrch/farol/apps/engine/modules/release/domain/delivery"
	"github.com/legrch/farol/apps/engine/modules/release/domain/selection"
	"github.com/legrch/farol/apps/engine/modules/release/domain/updater"
)

func TestReleaseOfflineUsesOnlyLocalInputs(t *testing.T) {
	one := container.ReleaseOffline(nil, nil)
	other := container.ReleaseOffline(nil, nil)
	if one.Service == nil || one.Service == other.Service || one.Service.Local == nil || one.Service.Fresh == nil {
		t.Fatal("expected an isolated delivery owner for each command")
	}
	query := service.FindQuery{Installed: selection.Installed{Version: "0.1.1-owner.beta.1", BuildVersion: "2"}, Channel: selection.OwnerBeta}
	got, err := one.Service.Find(t.Context(), query)
	var failure *delivery.Failure
	if got != nil || !errors.As(err, &failure) || failure.Code != delivery.CodeOf(selection.NetworkFailure) || failure.RetryAt != 0 || failure.Unknown {
		t.Fatal(got, err)
	}
	session := updater.RequestClosedUpdate()
	if session.Route(updater.EngineAbsent) != updater.ClaimProfile {
		t.Fatal("missing route")
	}
	if got, err := one.Settle(t.Context(), service.SettleCommand{}, session); got != nil || err == nil {
		t.Fatal("admitted missing owners")
	}
	if _, ok := session.BeginHandoff(); ok {
		t.Fatal("admitted handoff after refusal")
	}
}
