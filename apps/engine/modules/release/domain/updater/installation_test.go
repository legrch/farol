package updater

import (
	"strings"
	"testing"

	release "github.com/legrch/farol/apps/engine/modules/release/domain"
)

func TestInstallationBindsBothBuilds(t *testing.T) {
	i := Installation{
		Source: release.Build{Version: "0.1.0-owner.beta.9", BuildID: strings.Repeat("a", 64), Digest: strings.Repeat("b", 64)},
		Target: release.Build{Version: "0.1.0-owner.beta.10", BuildID: strings.Repeat("c", 64), Digest: strings.Repeat("d", 64)},
	}
	op := release.Operation{ID: strings.Repeat("1", 32), Source: i.Source, Target: i.Target}
	h := release.HelperSelfIdentity{PID: 45, ProcessStart: "original"}
	if !i.Advances(i.Target.BuildID) || i.Advances(i.Source.BuildID) || !i.Matches(op, h) {
		t.Fatal("valid selection")
	}
	for _, change := range []func(*Installation){
		func(p *Installation) { p.Source.Digest = i.Target.Digest },
		func(p *Installation) { p.Source.Version = i.Target.Version },
		func(p *Installation) { p.Source.Version = "0.1.0-owner.beta.11" },
		func(p *Installation) { p.Source.Version = "0.0.9" },
		func(p *Installation) { p.Source.BuildID = i.Target.BuildID },
		func(p *Installation) { p.Target.Digest = strings.Repeat("D", 64) },
		func(p *Installation) { p.Target.Version = "0.1.1" },
	} {
		p := i
		change(&p)
		if p.Advances(i.Target.BuildID) || p.Matches(op, h) {
			t.Fatal("changed selection", p)
		}
	}
	if i.Matches(op, release.HelperSelfIdentity{PID: 45}) || i.Matches(op, release.HelperSelfIdentity{ProcessStart: "original"}) {
		t.Fatal("missing process")
	}
	op.ID = ""
	if i.Matches(op, h) {
		t.Fatal("missing operation")
	}
}
