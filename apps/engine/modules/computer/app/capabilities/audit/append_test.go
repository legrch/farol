package audit

import (
	"context"
	"slices"
	"testing"

	capabilityport "github.com/legrch/farol/apps/engine/modules/computer/app/ports/capability"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/audit"
)

// The writer is answered while its rows are being written. The question is asked
// after that write, so the loss is its own to count and not the log's.
func TestAnAnswerGivenUpDuringTheWriteLeavesTheCountToItsWriter(t *testing.T) {
	s, store, _ := composed(t)
	store.fail = true
	items := []audit.Item{{Event: entry(t, 1, map[string]any{"outcome": "pending"})}}
	givenUp := func() bool { return store.appends == 1 }
	if appended, err := s.Append(context.Background(), capabilityport.AppendParams{
		Writer:   writer,
		Items:    items,
		Counters: nil,
		GivenUp:  givenUp,
	}); err != nil || appended.Entries[0] != audit.AppendUnknown || len(store.counters) != 0 {
		t.Fatal(appended, err, store.counters)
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
		items := []audit.Item{{Event: entry(t, 1, nil)}}
		stalled := func() bool {
			saves = store.saves
			return givenUp
		}
		if _, err := s.Append(context.Background(), capabilityport.AppendParams{
			Writer:   writer,
			Items:    items,
			Counters: nil,
			GivenUp:  stalled,
		}); err != nil || saves != 1 || store.saves != saves {
			t.Fatal(err, saves, store.saves)
		}
		if _, err := s.Observe(context.Background()); err != nil {
			t.Fatal(err)
		}
		if got := store.counters["owner"]; got.UnmappedCodes != 1 || (got.DroppedEntries == 0) != givenUp {
			t.Fatalf("%v %+v", givenUp, got)
		}
	}
}

func TestEachEntryIsKeptRefusedOrUnknown(t *testing.T) {
	s, store, _ := composed(t)
	bad := entry(t, 2, map[string]any{"kind": "not.a.kind"})
	if got := appended(t, s, entry(t, 1, nil), bad); !slices.Equal(got, []string{audit.AppendKept, audit.AppendRefused}) || len(store.entries) != 1 || store.pruned != 1 {
		t.Fatal(got, len(store.entries), store.pruned)
	}
	store.lose = true
	if got := appended(t, s, entry(t, 3, nil), bad); !slices.Equal(got, []string{audit.AppendUnknown, audit.AppendRefused}) || store.appends != 2 {
		t.Fatal(got, store.appends)
	}
	store.lose = false
	if got := appended(t, s, bad); !slices.Equal(got, []string{audit.AppendRefused}) || store.appends != 2 {
		t.Fatal("wrote a refused batch", got)
	}
}

func TestAFailedRetentionIsCounted(t *testing.T) {
	s, store, _ := composed(t)
	store.failPrune = true
	appended(t, s, entry(t, 1, nil))
	if store.counters["owner"].WriteFailures != 1 {
		t.Fatal(store.counters)
	}
}

func TestWhatARowCouldNotBeIsCountedByTheLog(t *testing.T) {
	s, store, _ := composed(t)
	bad := entry(t, 1, map[string]any{
		"kind":    "not.a.kind",
		"outcome": "unknown",
	})
	appended(t, s, bad, entry(t, 2, map[string]any{"code": "not a code"}))
	got := store.counters["owner"]
	if got.RejectedMetadata != 1 || got.DroppedEntries != 1 || got.UnrecordedUncertainEntries != 1 || got.UnmappedCodes != 1 || got.WriteFailures != 0 {
		t.Fatalf("%+v", got)
	}
	store.lose = true
	appended(t, s, entry(t, 3, map[string]any{"outcome": "pending"}), entry(t, 4, nil))
	got = store.counters["owner"]
	if got.WriteFailures != 1 || got.DroppedEntries != 3 || got.UnrecordedUncertainEntries != 2 {
		t.Fatalf("%+v", got)
	}
}
