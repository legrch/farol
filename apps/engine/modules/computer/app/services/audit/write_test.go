package audit

import (
	"context"
	"slices"
	"sync"
	"testing"

	"github.com/legrch/farol/apps/engine/modules/computer/domain/audit"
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

// The disk fails for a moment over a row nothing else will ever say, then
// recovers: the loss is owed until it is stored, so a restart still knows of it.
func TestALossTheDiskWouldNotTakeStaysOwed(t *testing.T) {
	for name, later := range map[string]func(*testing.T, *Service){
		"a later append": func(t *testing.T, s *Service) { appended(t, s, entry(t, 2, nil)) },
		"an empty one":   func(t *testing.T, s *Service) { appended(t, s) },
		"the runner": func(t *testing.T, s *Service) {
			if _, err := s.Observe(context.Background(), ObserveCommand{}); err != nil {
				t.Fatal(err)
			}
		},
		"the notice of a command": func(_ *testing.T, s *Service) { s.appendOwn(audit.Entry{}) },
		"the closing flush":       func(*testing.T, *Service) {},
	} {
		t.Run(name, func(t *testing.T) {
			ctx := context.Background()
			s, store, now := composed(t)
			store.fail, store.failSave = true, true
			if got := appended(t, s, entry(t, 1, map[string]any{"outcome": "pending"})); !slices.Equal(got, []string{Unknown}) {
				t.Fatal(got)
			}
			store.fail = false
			if flushed, err := s.Flush(ctx, FlushCommand{}); err != nil || flushed.Saved {
				t.Fatal("confirmed a count that is still owed", flushed, err)
			}
			store.failSave = false
			later(t, s)
			if name != "the closing flush" && store.counters["owner"].UnrecordedUncertainEntries != 1 {
				t.Fatal("still owed", store.counters)
			}
			if flushed, err := s.Flush(ctx, FlushCommand{Writer: writer, Counters: []byte(`{"writeFailures":0}`)}); err != nil || !flushed.Saved {
				t.Fatal(flushed, err)
			}
			if got := store.counters["owner"]; got.WriteFailures != 1 || got.DroppedEntries != 1 || got.UnrecordedUncertainEntries != 1 {
				t.Fatalf("%+v", got)
			}
			store.writer = "next"
			restarted := New(Dependencies{Repository: store, Clock: now, Limits: audit.Kept, Gate: &sync.Mutex{}})
			if _, err := restarted.Label(ctx, LabelCommand{Set: true, Workspaces: []Workspace{{"ws", "Project"}}}); err != nil {
				t.Fatal(err)
			}
			if got := looked(t, restarted, nil); got.Status != Incomplete {
				t.Fatal(got)
			}
		})
	}
}

// The writer is answered while its rows are being written. The question is asked
// after that write, so the loss is its own to count and not the log's.
func TestAnAnswerGivenUpDuringTheWriteLeavesTheCountToItsWriter(t *testing.T) {
	s, store, _ := composed(t)
	store.fail = true
	command := AppendCommand{Writer: writer, Items: []Item{{Event: entry(t, 1, map[string]any{"outcome": "pending"})}},
		GivenUp: func() bool { return store.appends == 1 }}
	if result, err := s.Append(context.Background(), command); err != nil || result.Entries[0] != Unknown || len(store.counters) != 0 {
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
		command := AppendCommand{Writer: writer, Items: []Item{{Event: entry(t, 1, nil)}}, GivenUp: func() bool {
			saves = store.saves
			return givenUp
		}}
		if _, err := s.Append(context.Background(), command); err != nil || saves != 1 || store.saves != saves {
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
