package update

import (
	"context"
	"testing"

	rules "github.com/legrch/farol/apps/engine/modules/release/domain/update"
)

func TestInitializeRecoversAndCheckDiscovers(t *testing.T) {
	f := setup(t, rules.Ports{})
	p := f.call(f.initialize)
	f.reply(rules.RecoverRetained, rules.Restored{})
	p.succeeds()
	p = f.call(f.check)
	f.reply(rules.Publish, rules.Done{})
	f.reply(rules.Discover, rules.Found{})
	f.reply(rules.Publish, rules.Done{})
	p.succeeds()
	// Within the interval only an explicit check discovers again.
	f.call(func(ctx context.Context) error {
		_, err := f.service.Check(ctx, CheckCommand{})
		return err
	}).succeeds()
	f.nothing()
	f.call(f.check)
	f.take(rules.Publish)
}

func TestManualCheckPreparesForAnOptedInOwner(t *testing.T) {
	f := setup(t, rules.Ports{ReadAutomatic: true})
	p := f.call(f.initialize)
	f.reply(rules.ReadAutomatic, confirmed(true, ""))
	f.reply(rules.RecoverRetained, rules.Restored{})
	f.drain()
	p.succeeds()
	p = f.call(func(ctx context.Context) error {
		_, err := f.service.ManualCheck(ctx, ManualCheckCommand{})
		return err
	})
	f.reply(rules.Publish, rules.Done{})
	f.reply(rules.Discover, found)
	f.reply(rules.Publish, rules.Done{})
	p.succeeds()
	f.reply(rules.Publish, rules.Done{})
	f.take(rules.Transfer)
}

func TestScheduledCheckCompletesAfterItsOwnWork(t *testing.T) {
	f := setup(t, rules.Ports{})
	f.started(rules.Restored{})
	p := f.call(func(ctx context.Context) error {
		_, err := f.service.ScheduledCheck(ctx, ScheduledCheckCommand{})
		return err
	})
	f.reply(rules.Publish, rules.Done{})
	if !p.running() {
		t.Fatal("completed before discovery")
	}
	f.reply(rules.Discover, rules.Found{})
	f.reply(rules.Publish, rules.Done{})
	p.succeeds()
}
