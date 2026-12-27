package update

import (
	"context"
	"testing"

	rules "github.com/legrch/farol/apps/engine/modules/release/domain/update"
)

func TestSkipAndLaterNameTheOfferedBuild(t *testing.T) {
	for _, tc := range []struct {
		kind rules.EffectKind
		run  func(*fixture, context.Context) error
	}{
		{rules.SkipBuild, func(f *fixture, ctx context.Context) error {
			_, err := f.service.Skip(ctx, SkipCommand{})
			return err
		}},
		{rules.DeferBuild, func(f *fixture, ctx context.Context) error {
			_, err := f.service.Later(ctx, LaterCommand{})
			return err
		}},
	} {
		f := setup(t, rules.Ports{})
		f.offered()
		p := f.call(func(ctx context.Context) error { return tc.run(f, ctx) })
		if effect := f.reply(tc.kind, rules.Done{}); effect.BuildID != build {
			t.Fatalf("%s of %q", tc.kind, effect.BuildID)
		}
		f.reply(rules.Publish, rules.Done{})
		p.succeeds()
	}
}

func TestDownloadRetainsTheVerifiedPackage(t *testing.T) {
	f := setup(t, rules.Ports{})
	f.offered()
	p := f.call(f.download)
	f.reply(rules.Publish, rules.Done{})
	f.reply(rules.Transfer, rules.Staged{Package: staged})
	if effect := f.reply(rules.Retain, rules.Done{}); effect.Package != staged {
		t.Fatalf("retained %+v", effect.Package)
	}
	f.reply(rules.Publish, rules.Done{})
	p.succeeds()
}

func TestPrepareLocalImportsAndReplacesTheExactBuild(t *testing.T) {
	f := setup(t, rules.Ports{PrepareLocal: true})
	f.retained()
	replace := func(id string) *pending {
		return f.call(func(ctx context.Context) error {
			_, err := f.service.PrepareLocal(ctx, PrepareLocalCommand{Replacing: true, BuildID: id})
			return err
		})
	}
	replace("other").succeeds()
	f.nothing()
	replace(build)
	f.reply(rules.Publish, rules.Done{})
	f.take(rules.Import)
}

func TestServicePreservesTheDisplayedOfferAcrossAdmission(t *testing.T) {
	f := setup(t, rules.Ports{})
	if service, err := NewOwner(rules.Ports{}, f.clock, f.timers, f.gate, f.keeper, ""); service != nil || err != ErrUnavailable {
		t.Fatal("missing generation accepted")
	}
	service, err := NewOwner(rules.Ports{}, f.clock, f.timers, f.gate, f.keeper, "owner")
	if err != nil {
		t.Fatal(err)
	}
	f.service = service
	f.offered()
	a := f.status().View.Offer
	next := found
	next.BuildID = "another-build"
	p := f.call(f.check)
	f.reply(rules.Publish, rules.Done{})
	f.reply(rules.Discover, next)
	published := f.reply(rules.Publish, rules.Done{})
	p.succeeds()
	b := f.status()
	if a == "" || b.View.Offer == "" || a == b.View.Offer || published.View.Offer != b.View.Offer {
		t.Fatal("wrong publication")
	}
	for _, key := range []string{"", a} {
		f.call(func(ctx context.Context) error {
			_, err := service.Download(ctx, DownloadCommand{Offer: key})
			return err
		}).succeeds()
		f.call(func(ctx context.Context) error { _, err := service.Skip(ctx, SkipCommand{Offer: key}); return err }).succeeds()
		f.call(func(ctx context.Context) error { _, err := service.Later(ctx, LaterCommand{Offer: key}); return err }).succeeds()
		f.nothing()
		if f.status() != b {
			t.Fatal("stale choice changed the current offer")
		}
	}
	p = f.call(func(ctx context.Context) error {
		_, err := service.Skip(ctx, SkipCommand{Offer: b.View.Offer})
		return err
	})
	if got := f.reply(rules.SkipBuild, rules.Done{}); got.BuildID != next.BuildID {
		t.Fatal("skipped wrong build")
	}
	f.reply(rules.Publish, rules.Done{})
	p.succeeds()
}
