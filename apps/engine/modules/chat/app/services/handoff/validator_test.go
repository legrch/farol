package handoff

import (
	"testing"

	"github.com/legrch/farol/apps/engine/modules/chat/domain/handoff"
)

func TestRecordValidatorAppliesTheRecordRules(t *testing.T) {
	for _, record := range []handoff.Record{{}, {Version: 1}, {Version: 1, Stage: handoff.Acknowledged}} {
		want := ValidateRecord(record)
		if want == nil {
			t.Fatalf("fixture %+v must be refused", record)
		}
		if got := (RecordValidator{}).Validate(record); got != want {
			t.Fatalf("Validate = %v, ValidateRecord = %v", got, want)
		}
	}
}

func TestRecordValidatorAppliesTheTransitionRules(t *testing.T) {
	var digest [32]byte
	for _, next := range []handoff.Record{{}, {Version: 1, Stage: handoff.Acknowledged}} {
		want := ValidateTransition(nil, digest, next)
		if want == nil {
			t.Fatalf("fixture %+v must be refused", next)
		}
		if got := (RecordValidator{}).ValidateTransition(nil, digest, next); got != want {
			t.Fatalf("ValidateTransition = %v, want %v", got, want)
		}
	}
}
