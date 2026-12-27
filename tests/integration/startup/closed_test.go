//go:build darwin || linux

package startup_test

import (
	"crypto/sha256"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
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
	if !session.BeginPreflight() || !session.ClaimIfVacant() {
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
	if !session.BeginPreflight() || !session.ClaimIfVacant() {
		t.Fatal("missing local route")
	}
	command := service.ApplyCommand{Session: session}
	if got, err := local.Apply(t.Context(), command); got != nil || err == nil {
		t.Fatal("admitted missing owners", got, err)
	}
	if got, err := local.Apply(t.Context(), command); got != nil || err == nil {
		t.Fatal("replayed spent route", got, err)
	}
	if session.BeginPreflight() || session.ClaimIfVacant() {
		t.Fatal("reopened spent route")
	}
}

// Nothing but the request file is read here: a valid one would act for the
// account that runs the tests.
func TestReleaseInstallationRefusesAnInvalidRequest(t *testing.T) {
	entry := container.ReleaseInstallation(strings.Repeat("a", 64))
	if first, second := entry.ID(), entry.ID(); !updater.ID(first) || first == second {
		t.Fatal("recovery IDs", first, second)
	}
	directory, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(directory, "request.json")
	data := []byte(`{"replaceReady":{}}`)
	if err := os.WriteFile(path, data, 0600); err != nil {
		t.Fatal(err)
	}
	for digest, code := range map[string]delivery.Code{
		strings.Repeat("0", 64):                delivery.InputChanged,
		fmt.Sprintf("%x", sha256.Sum256(data)): delivery.ReplaceReadyUnsupported,
	} {
		_, err := entry.Open(path, digest)
		var failure *delivery.Failure
		if !errors.As(err, &failure) || failure.Code != code || failure.Unknown {
			t.Fatal(err)
		}
	}
}
