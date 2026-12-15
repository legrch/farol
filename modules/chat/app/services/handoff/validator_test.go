package handoff

import (
	"testing"

	"github.com/legrch/farol/modules/chat/app/port"
)

func TestRecordValidatorAppliesTheRecordRules(t *testing.T) {
	for _, record := range []port.HandoffRecord{{}, {Version: 1}, {Version: 1, Stage: port.HandoffAcknowledged}} {
		want := ValidateRecord(record)
		if want == nil {
			t.Fatalf("fixture %+v must be refused", record)
		}
		if got := (RecordValidator{}).Validate(record); got != want {
			t.Fatalf("Validate = %v, ValidateRecord = %v", got, want)
		}
	}
}
