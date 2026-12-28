package update

import (
	"context"
	"testing"
	"testing/synctest"

	rules "github.com/legrch/farol/apps/engine/modules/release/domain/update"
)

func TestStatusIsOneObservation(t *testing.T) {
	f := setup(t, rules.Ports{})
	if got := f.status(); got.View.Phase != rules.Idle || got.Quit.Status != rules.QuitIdle || got.HandoffSafe || got.Lost || got.Pending != 0 {
		t.Fatalf("new %+v", got)
	}
	p := f.call(f.initialize)
	if got := f.status(); got.Pending != 1 {
		t.Fatalf("pending %d", got.Pending)
	}
	f.reply(rules.RecoverRetained, rules.Restored{})
	p.succeeds()
	if got := f.status(); got.Pending != 0 || !got.HandoffSafe {
		t.Fatalf("settled %+v", got)
	}
}

// The held choices are observed also when no port reads them, which the view
// leaves out.
func TestStatusHoldsAChoiceNoPortReads(t *testing.T) {
	f := setup(t, rules.Ports{WriteOnQuit: true})
	f.started(rules.Restored{})
	written := f.call(func(ctx context.Context) error {
		_, err := f.service.SetOnQuit(ctx, SetOnQuitCommand{Enabled: true})
		return err
	})
	f.reply(rules.WriteQuitPreference, rules.Preference{Status: rules.Confirmed, Enabled: true, Scope: rules.OnNormalQuit})
	written.succeeds()
	got := f.status()
	// What the rules hold of the other, which nothing can read or write, is off.
	if got.View.OnQuit.Status != "" || got.OnQuit.Status != rules.Confirmed || !got.OnQuit.Enabled ||
		got.View.Automatic.Status != "" || got.Automatic != (rules.Preference{Status: rules.Confirmed}) {
		t.Fatalf("%+v", got)
	}
}

func TestTheStandingOfALifetimeCarriesItsPorts(t *testing.T) {
	alive(t, func(t *testing.T, s *stand) {
		ports := rules.Ports{WriteOnQuit: true}
		s.open(t.Context(), ports)
		if at, err := s.Status(t.Context(), StatusQuery{}); err != nil || !at.Initializing || at.Pending != 1 || at.Ports != ports {
			t.Fatal(at, err)
		}
		s.answer(s.take(rules.RecoverRetained), rules.Restored{})
		synctest.Wait()
		if at, err := s.Status(gaveUp(t.Context()), StatusQuery{}); err != nil || at.Initializing || at.Pending != 0 || at.Ports != ports {
			t.Fatal(at, err)
		}
	})
}
