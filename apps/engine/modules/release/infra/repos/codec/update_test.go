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
