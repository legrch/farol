package audit

import (
	"context"
	"slices"
	"sync"
	"testing"

	"github.com/legrch/farol/apps/engine/modules/computer/domain/audit"
)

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
			if got := appended(t, s, entry(t, 1, map[string]any{"outcome": "pending"})); !slices.Equal(got, []string{audit.AppendUnknown}) {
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
			if got := looked(t, restarted, nil); got.Status != audit.Incomplete {
				t.Fatal(got)
			}
		})
	}
}
