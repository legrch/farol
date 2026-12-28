package update

import (
	"testing"
	"time"

	rules "github.com/legrch/farol/apps/engine/modules/release/domain/update"
	wire "github.com/legrch/farol/gen/desktop/v1"
)

func quitBody(deadline time.Duration, at, eligibility string) map[string]any {
	return map[string]any{
		"deadlineMillis": within(deadline), "kind": "ordinary-quit", "deadlineAt": at, "eligibility": eligibility,
	}
}

// consented is a ready package whose owner chose to install on a normal Quit.
func (f *fixture) consented() {
	f.t.Helper()
	open := f.start("release.update.open", deadlined(map[string]any{"ports": ported("readOnQuit", "applyOnQuit")}))
	f.answer(rules.ReadQuitPreference, map[string]any{"result": "confirmed", "enabled": true, "scope": "install-on-normal-quit"})
	is(f.t, f.perform(open, map[string]map[string]any{"recover": nothing}), "ok", "")
	f.retained()
}

// Asking again joins the one Quit of the lifetime and then answers its receipt.
func TestAQuitThatOutlastsItsCallerIsAskedAgain(t *testing.T) {
	bubble(t, func(f *fixture) {
		f.consented()
		first := f.start("release.update.quit", quitBody(time.Second, "9000", "eligible"))
		apply := f.take(rules.ApplyQuitting)
		if value(apply.DeadlineAt) != "9000" || apply.Package == nil {
			t.Fatalf("%+v", apply)
		}
		time.Sleep(time.Second)
		is(t, result(t, first), "unknown", "update_command_pending")
		if quit := f.state().Quit; quit.Status != "pending" || value(quit.DeadlineAt) != "9000" {
			t.Fatalf("%+v", quit)
		}
		second := f.start("release.update.quit", quitBody(time.Second, "9000", "eligible"))
		is(t, f.reply(apply, map[string]any{"result": "accepted"}), "ok", "")
		settled := f.perform(second, nil)
		if string(settled.Data) != `{"status":"accepted"}` {
			t.Fatal(string(settled.Data))
		}
		if receipt := decode[wire.ReleaseUpdateReceipt](t, settled); receipt.Status != "accepted" || receipt.Code != nil {
			t.Fatalf("%+v", receipt)
		}
		third := decode[wire.ReleaseUpdateReceipt](t, f.call("release.update.quit", quitBody(time.Second, "9000", "eligible")))
		if third.Status != "accepted" || f.poll() != nil {
			t.Fatalf("%+v", third)
		}
	})
}

// A host that does not say it may install gets no apply.
func TestAQuitCarriesItsEligibility(t *testing.T) {
	for eligibility, want := range map[string]string{"relaunch": "skipped", "unconfirmed": "blocked"} {
		t.Run(eligibility, func(t *testing.T) {
			bubble(t, func(f *fixture) {
				f.consented()
				quit := f.start("release.update.quit", quitBody(time.Second, "9000", eligibility))
				receipt := decode[wire.ReleaseUpdateReceipt](t, f.perform(quit, nil))
				if receipt.Status != want || receipt.Code == nil {
					t.Fatalf("%+v", receipt)
				}
			})
		})
	}
}

// A deadline that is no time of the clock is refused by the rules, not the wire.
func TestAQuitWithNoUsableDeadlineAppliesNothing(t *testing.T) {
	bubble(t, func(f *fixture) {
		f.consented()
		for _, at := range []string{"0", "18446744073709551615"} {
			quit := f.start("release.update.quit", quitBody(time.Second, at, "eligible"))
			if receipt := decode[wire.ReleaseUpdateReceipt](t, f.perform(quit, nil)); receipt.Status == "accepted" {
				t.Fatalf("%s: %+v", at, receipt)
			}
		}
	})
}
