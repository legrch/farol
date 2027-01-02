package ledger

import (
	"testing"

	capabilityport "github.com/legrch/farol/apps/engine/modules/chat/app/ports/capability"
	"github.com/legrch/farol/apps/engine/modules/chat/domain/operation"
)

func TestAPreparedAnswerHasTheStoredRecord(t *testing.T) {
	d := profile(t)
	s, _ := d.opened()
	result, err := s.Prepare(background, capabilityport.PrepareLedgerParams{
		ID:   one,
		Kind: operation.Readonly,
	})
	must(t, err)
	want := operation.Record{
		ID:      one,
		Kind:    operation.Readonly,
		Phase:   operation.Prepared,
		Created: d.clock.at,
		Updated: d.clock.at,
	}
	if result != want {
		t.Fatal(result)
	}
}
