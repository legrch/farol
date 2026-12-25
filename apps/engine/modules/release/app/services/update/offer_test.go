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
