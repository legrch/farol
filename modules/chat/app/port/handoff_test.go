package port

import (
	"reflect"
	"testing"
)

func TestHandoffCopyOwnsEveryMutableValue(t *testing.T) {
	exit := 0
	original := HandoffRecord{
		Receipt:     RetirementReceipt{Write: RetirementWrite{Turns: []RetirementTurn{{ReleasedRevision: 5}}}},
		ACK:         &HandoffACK{Publication: HandoffPublication{HandoffID: "acknowledged"}},
		Terminal:    &HandoffTerminal{ExitCode: &exit},
		Consumption: &HandoffConsumption{AttemptID: "attempt"},
	}
	copied := CopyHandoff(original)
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
	if empty := CopyHandoff(HandoffRecord{}); empty.ACK != nil || empty.Terminal != nil || empty.Consumption != nil {
		t.Fatal("copy invented an absent step")
	}
}
