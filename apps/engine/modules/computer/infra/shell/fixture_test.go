package shell

import (
	"context"
	"testing"

	"github.com/legrch/farol/apps/engine/modules/computer/domain/authority"
	nativeprocess "github.com/legrch/farol/apps/engine/modules/computer/infra/process"
)

func TestFixtureBuildsAFactoryWithExactlyItsSteps(t *testing.T) {
	scratch := func(context.Context) (Scratch, error) { return Scratch{Path: "/private/tmp/farol-shell-x"}, nil }
	witness := func(string) (authority.RootIdentity, error) {
		return authority.RootIdentity{Device: "1", Inode: "2"}, nil
	}
	state := &nativeprocess.ProtectedBundle{Path: "/state"}
	f := (&Fixture{Config: Config{RuntimeID: "runtime"}, Lifetime: context.Background(), Clock: fixedClock{}, Valid: validID,
		ProtectedState: state, Scratch: scratch, RootIdentity: witness}).Factory()
	if f.config.RuntimeID != "runtime" || f.protectedState != state || f.prepare != nil || f.lifetime == nil || f.clock == nil || f.valid == nil {
		t.Fatal("fixture fields lost", f)
	}
	if got, err := f.scratch(context.Background()); err != nil || got.Path != "/private/tmp/farol-shell-x" {
		t.Fatal("scratch step lost")
	}
	if got, err := f.rootIdentity(""); err != nil || got.Inode != "2" {
		t.Fatal("root witness step lost")
	}
}
