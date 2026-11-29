package journal

import (
	"errors"
	"testing"

	"github.com/legrch/farol/modules/release/app/port"
)

func TestJournalFailureKeepsCodeAndCauseButHidesCauseText(t *testing.T) {
	cause := errors.New("private /Users/someone/path detail")
	err := journalFailure(port.JournalUnproven, cause, nil)
	if err.Error() != port.JournalUnproven.Error() {
		t.Fatalf("public text %q leaked the cause", err.Error())
	}
	if !errors.Is(err, port.JournalUnproven) || !errors.Is(err, cause) {
		t.Fatal("the classification code or the original cause was lost")
	}
	if errors.Is(err, port.JournalInvalid) {
		t.Fatal("an unrelated code matched")
	}
}

func TestNilJournalFailureIsUnavailable(t *testing.T) {
	var f *failure
	if f.Error() != port.JournalUnavailable.Error() {
		t.Fatalf("nil failure text = %q", f.Error())
	}
	if f.Unwrap() != nil {
		t.Fatal("nil failure unwrapped to causes")
	}
}
