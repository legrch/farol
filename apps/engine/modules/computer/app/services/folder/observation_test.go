package folder

import (
	"context"
	"testing"

	"github.com/legrch/farol/apps/engine/modules/computer/domain/connector"

	"github.com/legrch/farol/apps/engine/modules/computer/app/ports/capability"
)

// Only a record that may have taken effect holds its acknowledgement back.
func TestASettledHistoricalRecordNeedsNoMark(t *testing.T) {
	for name, record := range map[string]*capability.FolderRecorded{
		"never admitted": nil, "failed": {Phase: "failed", Failure: "WORKSPACE_MUTATION_CONFLICT"},
	} {
		w, s := opened(t, "legacy")
		w.journal = record
		got := must[*AcknowledgeResult](t)(s.Acknowledge(context.Background(), AcknowledgeCommand{OperationID: pendedA})).Outcome
		if got.Status != connector.RecordDone || w.doc.Flag(marked) {
			t.Error(name, got, w.calls)
		}
	}
}
