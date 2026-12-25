package codec

import (
	"errors"
	"strings"
	"testing"

	release "github.com/legrch/farol/apps/engine/modules/release/domain"
)

func acceptedOperation() Operation {
	return Operation{ID: strings.Repeat("e", 32), Source: Build{strings.Repeat("a", 64), "0.1.8-owner.beta.1", strings.Repeat("b", 64)}, Target: Build{strings.Repeat("c", 64), "0.1.9-owner.beta.1", strings.Repeat("d", 64)}}
}

func TestJournalRoundTripRetainsUnknownLaunch(t *testing.T) {
	j := Journal{Schema: "farol.installed-update-journal/1", Operation: acceptedOperation(), Phase: "launch_requested"}
	encoded, err := EncodeJournal(j)
	if err != nil || len(encoded) == 0 || encoded[len(encoded)-1] != '\n' {
		t.Fatalf("encode: %v", err)
	}
	decoded, err := DecodeJournal(encoded, j.Operation)
	if err != nil || *decoded != j {
		t.Fatalf("roundtrip: %+v, %v", decoded, err)
	}
	domain := decoded.Domain()
	source, target := domain.Operation.Source, domain.Operation.Target
	got := release.Assess(release.Observation{Operation: domain.Operation, Journal: &domain, Complete: true, Slot: &target, Previous: &source})
	if got.Kind != release.RollbackAvailable || got.Launch != release.LaunchUnknown {
		t.Fatalf("parsing inferred launch/process success: %+v", got)
	}
	crossed := j.Operation
	crossed.Source.Digest = strings.Repeat("f", 64)
	if _, err := DecodeJournal(encoded, crossed); !errors.Is(err, BindingMismatch) {
		t.Fatalf("source labels bypassed full binding: %v", err)
	}
	j.Schema = "other"
	if _, err := EncodeJournal(j); !errors.Is(err, Invalid) {
		t.Fatalf("new schema admitted: %v", err)
	}
}

// The bytes on a disk today. The Go helper of v0.5.29 to v0.5.34 has the encoder
// of this package, unchanged; the Python helper it replaced sorted its keys; the
// desktop writes the order of the Go helper when it settles a journal.
func TestHelperJournalBytesOfReleasedVersionsAreRead(t *testing.T) {
	op := acceptedOperation()
	source := [3]string{op.Source.BuildID, op.Source.Digest, op.Source.Version}
	target := [3]string{op.Target.BuildID, op.Target.Digest, op.Target.Version}
	inOrder := func(b [3]string) string {
		return `{"digest":"` + b[1] + `","version":"` + b[2] + `","buildId":"` + b[0] + `"}`
	}
	sorted := func(b [3]string) string {
		return `{"buildId":"` + b[0] + `","digest":"` + b[1] + `","version":"` + b[2] + `"}`
	}
	for _, phase := range []string{"prepared", "predecessor_saved", "new_installed", "verified", "rollback_started", "rolled_back", "launch_requested", "completed", "cancelled", "cancel_launch_requested", "cancel_completed", "rollback_launch_requested", "rollback_completed"} {
		want := Journal{Schema: "farol.installed-update-journal/1", Operation: op, Phase: phase}
		helper := `{"schema":"farol.installed-update-journal/1","operationId":"` + op.ID + `","source":` + inOrder(source) + `,"target":` + inOrder(target) + `,"phase":"` + phase + `"}` + "\n"
		python := `{"operationId":"` + op.ID + `","phase":"` + phase + `","schema":"farol.installed-update-journal/1","source":` + sorted(source) + `,"target":` + sorted(target) + `}` + "\n"
		for _, written := range []string{helper, python} {
			got, err := DecodeJournal([]byte(written), op)
			if err != nil || *got != want {
				t.Fatalf("%s: %+v, %v", phase, got, err)
			}
		}
		if now, err := EncodeJournal(want); err != nil || string(now) != helper {
			t.Fatalf("%s: the helper's bytes changed: %s, %v", phase, now, err)
		}
	}
}

// A Quit that was not confirmed is said in the helper's log, never here: the
// desktop refuses a journal that carries it, so this reader does too.
func TestJournalHasNoNote(t *testing.T) {
	data, err := EncodeJournal(Journal{Schema: "farol.installed-update-journal/1", Operation: acceptedOperation(), Phase: "prepared"})
	if err != nil {
		t.Fatal(err)
	}
	noted := strings.Replace(string(data), "{", `{"note":"predecessor_drain_unconfirmed",`, 1)
	if j, err := DecodeJournal([]byte(noted), acceptedOperation()); j != nil || !errors.Is(err, Invalid) {
		t.Fatalf("a journal with a note was read: %+v, %v", j, err)
	}
}
