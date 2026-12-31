package audit

import (
	"testing"

	"github.com/legrch/farol/apps/engine/modules/computer/domain/audit"
)

func TestLostRowsAreCountedAndStoredAtOnce(t *testing.T) {
	s, store, _ := composed(t)
	s.Lost(audit.Counters{DroppedEntries: 2})
	if store.counters["owner"].DroppedEntries != 2 {
		t.Fatal(store.counters)
	}
	var absent *Capability
	absent.Lost(audit.Counters{DroppedEntries: 1})
}
