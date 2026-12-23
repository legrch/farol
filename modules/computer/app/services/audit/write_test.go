package audit

import (
	"context"
	"slices"
	"testing"

	"github.com/legrch/farol/modules/computer/domain/audit"
)

func TestEachEntryIsKeptRefusedOrUnknown(t *testing.T) {
	s, store, _ := composed(t)
	bad := entry(t, 2, map[string]any{"kind": "not.a.kind"})
	if got := appended(t, s, entry(t, 1, nil), bad); !slices.Equal(got, []string{Kept, Refused}) || len(store.entries) != 1 || store.pruned != 1 {
		t.Fatal(got, len(store.entries), store.pruned)
	}
	store.lose = true
	if got := appended(t, s, entry(t, 3, nil), bad); !slices.Equal(got, []string{Unknown, Refused}) || store.appends != 2 {
		t.Fatal(got, store.appends)
	}
	store.lose = false
	if got := appended(t, s, bad); !slices.Equal(got, []string{Refused}) || store.appends != 2 {
		t.Fatal("wrote a refused batch", got)
	}
}

func TestAWritersCountersAreStoredAsItSendsThem(t *testing.T) {
	s, store, _ := composed(t)
	counters := []byte(`{"writeFailures":2,"droppedEntries":1}`)
	result, err := s.Append(context.Background(), AppendCommand{Writer: writer, Counters: counters})
	if err != nil || !result.Saved || store.counters[writer].WriteFailures != 2 || store.appends != 0 {
		t.Fatal(result, err)
	}
	store.failSave = true
	if flushed, err := s.Flush(context.Background(), FlushCommand{Writer: writer, Counters: counters}); err != nil || flushed.Saved {
		t.Fatal(flushed, err)
	}
	store.failSave = false
	for _, command := range []FlushCommand{{Writer: "../x", Counters: counters}, {Writer: writer, Counters: []byte("{")}} {
		if flushed, _ := s.Flush(context.Background(), command); flushed.Saved {
			t.Error("stored", command)
		}
	}
	if flushed, _ := s.Flush(context.Background(), FlushCommand{}); !flushed.Saved {
		t.Fatal("nothing to store failed")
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

func TestTheOwnersNamesAreCurrentEvenWhenTheFileIsNot(t *testing.T) {
	s, store, _ := composed(t)
	ctx := context.Background()
	store.labels = []audit.Label{{WorkspaceID: "old", Label: "Old"}}
	if got, err := s.Label(ctx, LabelCommand{}); err != nil || len(got.Workspaces) != 1 || got.Workspaces[0] != (Workspace{"old", "Old"}) {
		t.Fatal(got, err)
	}
	store.failSave = true
	got, err := s.Label(ctx, LabelCommand{Set: true, Workspaces: []Workspace{{"new", " N\tame"}}})
	if err != nil || got.Saved || got.Workspaces[0] != (Workspace{"new", " Name"}) {
		t.Fatal(got, err)
	}
	for _, bad := range []LabelCommand{{Set: true, Workspaces: []Workspace{{"bad!", "x"}}}, {Set: true, Workspaces: make([]Workspace, 129)}} {
		if _, err := s.Label(ctx, bad); err == nil {
			t.Error("taken", len(bad.Workspaces))
		}
	}
	if got, _ := s.Label(ctx, LabelCommand{}); got.Workspaces[0].ID != "new" {
		t.Fatal("a refused index replaced the current one")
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
