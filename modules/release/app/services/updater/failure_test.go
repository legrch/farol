package updater

import (
	"errors"
	"strings"
	"testing"

	"github.com/legrch/farol/modules/release/app/port"
)

// join is nil without a cause and passes a single sent refusal unchanged;
// any other cause beside it makes the outcome unknown.
func TestJoinPassesOnlyALoneSentRefusal(t *testing.T) {
	if join(true) != nil || join(true, nil, nil) != nil {
		t.Fatal("join without a cause")
	}
	sent := &refused{operationID: strings.Repeat("1", 32), phase: "refused", code: "digest"}
	if got := join(true, nil, sent, nil); got != sent {
		t.Fatalf("a lone sent refusal was wrapped: %#v", got)
	}
	cleanup := errors.New("private cleanup")
	got := join(false, sent, cleanup)
	var f *port.UpdaterFailure
	if !errors.As(got, &f) || !f.Uncertain() || !errors.Is(got, cleanup) {
		t.Fatalf("a refusal beside a cleanup failure was not unknown: %#v", got)
	}
	var typedNil *refused
	if got = join(false, typedNil); got == error(typedNil) {
		t.Fatal("a typed-nil refusal passed unchanged")
	}
	record := &refusalRecord{phase: "refused", code: "digest"}
	if !errors.As(join(false, record), &f) || !f.Uncertain() {
		t.Fatal("an unsent refusal record is certain")
	}
}

// A panic becomes an unknown failure whose public text is fixed and whose
// error cause stays reachable.
func TestCallContainsPanics(t *testing.T) {
	cause := errors.New("private-panic /never-in-public-text")
	err := call(func() error { panic(cause) })
	var f *port.UpdaterFailure
	if !errors.As(err, &f) || !f.Uncertain() || !errors.Is(err, cause) || strings.Contains(err.Error(), "private") {
		t.Fatalf("panic not contained: %#v", err)
	}
	err = call(func() error { panic("text") })
	var p *panicked
	if !errors.As(err, &p) || p.Error() != "release_closed_helper_callback_panicked" || p.Unwrap() != nil {
		t.Fatalf("a non-error panic: %#v", err)
	}
	plain := errors.New("plain")
	if call(func() error { return plain }) != plain || call(func() error { return nil }) != nil {
		t.Fatal("call changed a returned value")
	}
	if fail(false).Error() != "release_closed_helper_refused_or_unknown" {
		t.Fatal("outer text")
	}
}
