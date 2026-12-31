package audit

import (
	"context"
	"testing"

	"github.com/legrch/farol/apps/engine/modules/computer/domain/audit"
)

// The writer is answered while its rows are being written. The question is asked
// after that write, so the loss is its own to count and not the log's.
func TestAnAnswerGivenUpDuringTheWriteLeavesTheCountToItsWriter(t *testing.T) {
	s, store, _ := composed(t)
	store.fail = true
	command := AppendCommand{Writer: writer, Items: []audit.Item{{Event: entry(t, 1, map[string]any{"outcome": "pending"})}}}
	givenUp := func() bool { return store.appends == 1 }
	if result, err := s.writerFor(givenUp).Append(context.Background(), command); err != nil || result.Entries[0] != audit.AppendUnknown || len(store.counters) != 0 {
		t.Fatal(result, err, store.counters)
	}
}

// The older debt is what the disk makes this batch wait for. Its writer is given
// up on meanwhile, so the batch is the writer's to count, and nothing waits after
// the question.
func TestABatchAsksWhoCountsItAfterItsLastWait(t *testing.T) {
	for _, givenUp := range []bool{true, false} {
		s, store, _ := composed(t)
		s.owe(audit.Counters{UnmappedCodes: 1})
		store.fail = true
		saves := -1
		command := AppendCommand{Writer: writer, Items: []audit.Item{{Event: entry(t, 1, nil)}}}
		stalled := func() bool {
			saves = store.saves
			return givenUp
		}
		if _, err := s.writerFor(stalled).Append(context.Background(), command); err != nil || saves != 1 || store.saves != saves {
			t.Fatal(err, saves, store.saves)
		}
		if _, err := s.Observe(context.Background(), ObserveCommand{}); err != nil {
			t.Fatal(err)
		}
		if got := store.counters["owner"]; got.UnmappedCodes != 1 || (got.DroppedEntries == 0) != givenUp {
			t.Fatalf("%v %+v", givenUp, got)
		}
	}
}
