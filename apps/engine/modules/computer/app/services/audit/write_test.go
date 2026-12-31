package audit

import (
	"slices"
	"testing"

	"github.com/legrch/farol/apps/engine/modules/computer/domain/audit"
)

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
	bad := entry(t, 1, map[string]any{"kind": "not.a.kind", "outcome": "unknown"})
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
