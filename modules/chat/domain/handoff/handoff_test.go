package handoff

import (
	"reflect"
	"testing"

	"github.com/legrch/farol/modules/chat/domain/journal"
)

func TestHandoffCopyOwnsEveryMutableValue(t *testing.T) {
	exit := 0
	original := Record{
		Receipt:     journal.RetirementReceipt{Write: journal.RetirementWrite{Turns: []journal.RetirementTurn{{ReleasedRevision: 5}}}},
		ACK:         &ACK{Publication: Publication{HandoffID: "acknowledged"}},
		Terminal:    &Terminal{ExitCode: &exit},
		Consumption: &Consumption{AttemptID: "attempt"},
	}
	copied := CopyRecord(original)
	if !reflect.DeepEqual(original, copied) {
		t.Fatal("copy differs from original")
	}
	copied.Receipt.Write.Turns[0].ReleasedRevision = 6
	copied.ACK.Publication.HandoffID = "changed"
	*copied.Terminal.ExitCode = 7
	copied.Consumption.AttemptID = "changed"
	if original.Receipt.Write.Turns[0].ReleasedRevision != 5 || original.ACK.Publication.HandoffID != "acknowledged" || exit != 0 || original.Consumption.AttemptID != "attempt" {
		t.Fatal("copy shares mutable storage")
	}
	if empty := CopyRecord(Record{}); empty.ACK != nil || empty.Terminal != nil || empty.Consumption != nil {
		t.Fatal("copy invented an absent step")
	}
}
