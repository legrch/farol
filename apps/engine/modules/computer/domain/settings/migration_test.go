package settings

import (
	"strings"
	"testing"

	"github.com/legrch/farol/tests/support/documentfixture"
)

func TestALoadWithdrawsWhatAnOlderBuildLeft(t *testing.T) {
	d := documentfixture.Rich(t)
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
