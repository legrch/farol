package ledger

import (
	"testing"

	"github.com/legrch/farol/apps/engine/modules/chat/domain/operation"
)

func TestAPreparedAnswerHasTheStoredRecord(t *testing.T) {
	d := profile(t)
	s, _ := d.opened()
	result, err := s.Prepare(background, one, operation.Readonly)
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
