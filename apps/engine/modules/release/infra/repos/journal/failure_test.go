package journal

import (
	"errors"
	release "github.com/legrch/farol/apps/engine/modules/release/domain"
	"testing"
)

func TestJournalFailureKeepsCodeAndCauseButHidesCauseText(t *testing.T) {
	cause := errors.New("private /Users/someone/path detail")
	err := journalFailure(release.JournalUnproven, cause, nil)
	if err.Error() != release.JournalUnproven.Error() {
		t.Fatalf("public text %q leaked the cause", err.Error())
	}
	if !errors.Is(err, release.JournalUnproven) || !errors.Is(err, cause) {
		t.Fatal("the classification code or the original cause was lost")
	}
	if errors.Is(err, release.JournalInvalid) {
		t.Fatal("an unrelated code matched")
	}
}

func TestNilJournalFailureIsUnavailable(t *testing.T) {
	var f *failure
	if f.Error() != release.JournalUnavailable.Error() {
		t.Fatalf("nil failure text = %q", f.Error())
	}
	if f.Unwrap() != nil {
		t.Fatal("nil failure unwrapped to causes")
	}
}
