package update

import (
	"context"
	"testing"

	rules "github.com/legrch/farol/apps/engine/modules/release/domain/update"
)

func TestRestartHandsTheRetainedPackageToTheHelper(t *testing.T) {
	f := setup(t, rules.Ports{})
	f.retained()
	p := f.call(f.restart)
	f.reply(rules.Publish, rules.Done{})
	effect := f.reply(rules.Apply, rules.Handoff{Status: rules.Accepted})
	if effect.Package != staged || effect.Confirmed != "" {
		t.Fatalf("applied %+v", effect)
	}
	p.succeeds()
}

func TestConfirmRestartCarriesTheConfirmedVersion(t *testing.T) {
	f := setup(t, rules.Ports{})
	f.retained()
	confirm := func(version string) *pending {
		return f.call(func(ctx context.Context) error {
			_, err := f.service.ConfirmRestart(ctx, ConfirmRestartCommand{Version: version})
			return err
		})
	}
	confirm("1.0.0").succeeds()
	f.nothing()
	confirm("2.0.0")
	f.reply(rules.Publish, rules.Done{})
	if effect := f.take(rules.Apply); effect.Confirmed != "2.0.0" {
		t.Fatalf("confirmed %q", effect.Confirmed)
	}
}

func TestAnInstallationNobodyCanKeepNeverReachesTheDesktop(t *testing.T) {
	const code = "UPDATE_HELPER_LIFETIME_UNAVAILABLE"
	t.Run("restart", func(t *testing.T) {
		f := setup(t, rules.Ports{})
		f.retained()
		p := f.call(f.restart)
		f.reply(rules.Publish, rules.Done{})
		// The launcher goes after the updater was opened and the restart was asked for.
		f.keeper.gone = true
		if shown := f.reply(rules.Publish, rules.Done{}).View; shown.Phase != rules.Ready || shown.BlockedBy != code {
			t.Fatalf("shown %+v", shown)
		}
		p.succeeds()
		f.nothing()
		if f.status().Pending != 0 {
			t.Fatal("the installation is still outstanding")
		}
	})
	t.Run("quit", func(t *testing.T) {
		f := setup(t, rules.Ports{ReadOnQuit: true, ApplyOnQuit: true})
		f.retained()
		f.keeper.gone = true
		var receipt rules.Receipt
		p := f.quit(&receipt, 9_000)
		f.nothing()
		p.succeeds()
		if receipt.Status != rules.ReceiptBlocked || receipt.Code != code {
			t.Fatalf("receipt %+v", receipt)
		}
	})
}
