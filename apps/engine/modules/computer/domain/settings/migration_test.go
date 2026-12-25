package settings

import (
	"strings"
	"testing"

	"github.com/legrch/farol/apps/engine/modules/computer/domain/document"
)

func TestAnOlderPendingSendIsSeparatedOnce(t *testing.T) {
	d := rich(t).With("setup.connect.outcomeUnknown", true).With("setup.connect.needsAction", legacyPendingApp)
	if !Separable(d) {
		t.Fatal("not separable")
	}
	next := made(t, Separate, d)
	if !next.Flag("connectors.secureMcp.appVerificationPending") || next.Count("revision") != 11 || Separable(next) {
		t.Fatal(next.Count("revision"))
	}
	for name, other := range map[string]*document.Object{
		"another text":   d.With("setup.connect.needsAction", "Check."),
		"not ready":      d.With("connectors.secureMcp.runtime.state", "unreachable"),
		"no challenge":   d.With("connectors.secureMcp.challenge", nil),
		"other runtime":  d.With("connectors.secureMcp.generation", uint64(4)),
		"nothing unsent": d.With("setup.connect.outcomeUnknown", false),
	} {
		if Separable(other) {
			t.Error(name)
		}
	}
}

func TestALoadWithdrawsWhatAnOlderBuildLeft(t *testing.T) {
	d := rich(t)
	if Withdrawable(d) || Floor(d, Withdrawn(d), 0) != 0 {
		t.Fatal("a current document")
	}
	old := d.With("nativeHosts.codex.taskSource.localVerification.buildId", strings.Repeat("0", 64))
	withdrawn := Withdrawn(old)
	if !Withdrawable(old) || withdrawn.Get("nativeHosts.codex.taskSource") != nil {
		t.Fatal("source kept")
	}
	if Floor(old, withdrawn, 0) != 3 || Floor(old, withdrawn, 7) != 7 {
		t.Fatal("floor")
	}
	// Saving the withdrawal states exactly one revision.
	saved, err := Publication(old, Revised, Write{})
	if err != nil || saved.Count("revision") != 11 || saved.Get("nativeHosts.codex.taskSource") != nil {
		t.Fatal(err, saved.Count("revision"))
	}
}
