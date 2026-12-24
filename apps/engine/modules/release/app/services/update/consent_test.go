package update

import (
	"context"
	"testing"

	rules "github.com/legrch/farol/apps/engine/modules/release/domain/update"
)

func TestAChoiceReturnsWhatWasWritten(t *testing.T) {
	f := setup(t, every())
	f.started(rules.Restored{})
	var automatic, onQuit rules.Preference
	p := f.call(func(ctx context.Context) error {
		result, err := f.service.SetAutomatic(ctx, SetAutomaticCommand{Enabled: true, Scope: rules.DownloadAndInstall})
		if err == nil {
			automatic = result.Preference
		}
		return err
	})
	if effect := f.reply(rules.WriteAutomatic, confirmed(true, rules.DownloadAndInstall)); !effect.Enabled || effect.Scope != rules.DownloadAndInstall {
		t.Fatalf("wrote %+v", effect)
	}
	p.succeeds()
	f.drain()
	p = f.call(func(ctx context.Context) error {
		result, err := f.service.SetOnQuit(ctx, SetOnQuitCommand{Enabled: false})
		if err == nil {
			onQuit = result.Preference
		}
		return err
	})
	if effect := f.reply(rules.WriteQuitPreference, confirmed(false, rules.OnNormalQuit)); effect.Enabled {
		t.Fatalf("wrote %+v", effect)
	}
	p.succeeds()
	if automatic != confirmed(true, rules.DownloadAndInstall) || onQuit != confirmed(false, rules.OnNormalQuit) {
		t.Fatalf("results %+v %+v", automatic, onQuit)
	}
}

func (f *fixture) acknowledge(key string) *pending {
	f.t.Helper()
	return f.call(func(ctx context.Context) error {
		_, err := f.service.Acknowledge(ctx, AcknowledgeCommand{Key: key})
		return err
	})
}

func TestAcknowledgeMarksTheShownNotice(t *testing.T) {
	f := setup(t, every())
	f.offered()
	f.acknowledge("another").succeeds()
	f.nothing()
	p := f.acknowledge("noticed")
	if effect := f.reply(rules.MarkSeen, rules.Done{}); effect.Key != "noticed" {
		t.Fatalf("marked %q", effect.Key)
	}
	p.succeeds()
	if !f.status().View.Notice.Seen {
		t.Fatal("not seen")
	}
}
