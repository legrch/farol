//go:build darwin || linux

package startup_test

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/legrch/farol/apps/engine/boot/container"
	service "github.com/legrch/farol/apps/engine/modules/release/app/services/delivery"
	release "github.com/legrch/farol/apps/engine/modules/release/domain"
	"github.com/legrch/farol/apps/engine/modules/release/domain/delivery"
	"github.com/legrch/farol/apps/engine/modules/release/domain/selection"
	"github.com/legrch/farol/apps/engine/modules/release/domain/updater"
	native "github.com/legrch/farol/apps/engine/modules/release/infra/native/updater"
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

func TestReleaseLocalUpdateRefusesMissingOwnersAndReplay(t *testing.T) {
	local := container.ReleaseLocalUpdate(nil, nil)
	if local.Offline.Service == nil || local.Encode == nil || local.Parser == nil || local.Transfer == nil {
		t.Fatal("local update composition is incomplete")
	}
	unclaimed := updater.RequestClosedUpdate()
	if got, err := local.Apply(t.Context(), service.ApplyCommand{Session: unclaimed}); got != nil || err == nil {
		t.Fatal("admitted unclaimed route", got, err)
	}
	session := updater.RequestClosedUpdate()
	if session.Route(updater.EngineAbsent) != updater.ClaimProfile {
		t.Fatal("missing local route")
	}
	command := service.ApplyCommand{Session: session}
	if got, err := local.Apply(t.Context(), command); got != nil || err == nil {
		t.Fatal("admitted missing owners", got, err)
	}
	if got, err := local.Apply(t.Context(), command); got != nil || err == nil {
		t.Fatal("replayed spent route", got, err)
	}
	if session.Route(updater.EngineAbsent) != updater.NoRoute {
		t.Fatal("reopened spent route")
	}
}

func TestReleaseInstallationConsumesInvalidLocalSelection(t *testing.T) {
	ctx, cancel := context.WithTimeout(t.Context(), time.Second)
	defer cancel()
	entry := container.ReleaseInstallation("invalid", updater.Installation{}, native.PackageLoan{})
	if entry.WithOwner == nil {
		t.Fatal("missing local owner")
	}
	session := updater.RequestClosedUpdate()
	if session.Route(updater.EngineAbsent) != updater.ClaimProfile {
		t.Fatal("route")
	}
	alias := *session
	cmd := service.ApplyCommand{Session: session, Source: release.Build{Version: "old", BuildID: "invalid", Digest: "invalid"}, Path: "invalid", Manifest: []byte("{}")}
	if got, err := entry.Run(ctx, cmd); got != nil || err == nil {
		t.Fatal("admitted invalid package")
	}
	if alias.BeginInspection() {
		t.Fatal("retained inspection permission")
	}
	cmd.Session = &alias
	if got, err := entry.Run(ctx, cmd); got != nil || err == nil {
		t.Fatal("replayed local route")
	}
}
