package handoff

import (
	"testing"

	"github.com/legrch/farol/apps/engine/modules/chat/domain"
)

func TestReceiptPreservesRefusalClassification(t *testing.T) {
	r := capturedRecord()
	if err := r.Validate(); err != nil {
		t.Fatal(err)
	}
	w := &r.Receipt.Write
	w.PreviousRevision, w.Revision = 1, 2
	if err := r.Validate(); err != domain.ErrHandoffRefused {
		t.Fatalf("empty with prior activity: %v", err)
	}
	w.Turns = nil
	if err := r.Validate(); err != domain.ErrHandoffInvalid {
		t.Fatalf("missing turns: %v", err)
	}
}
