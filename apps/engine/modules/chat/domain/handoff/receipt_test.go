package handoff

import "testing"

func TestReceiptPreservesRefusalClassification(t *testing.T) {
	r := capturedRecord()
	if err := r.Validate(); err != nil {
		t.Fatal(err)
	}
	w := &r.Receipt.Write
	w.PreviousRevision, w.Revision = 1, 2
	if err := r.Validate(); err != Refused {
		t.Fatalf("empty with prior activity: %v", err)
	}
	w.Turns = nil
	if err := r.Validate(); err != Invalid {
		t.Fatalf("missing turns: %v", err)
	}
}
