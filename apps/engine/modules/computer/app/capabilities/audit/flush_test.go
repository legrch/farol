package audit

import (
	"context"
	"slices"
	"sync"
	"testing"

	capabilityport "github.com/legrch/farol/apps/engine/modules/computer/app/ports/capability"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/audit"
)

func TestAWritersCountersAreStoredAsItSendsThem(t *testing.T) {
	s, store, _ := composed(t)
	counters := []byte(`{"writeFailures":2,"droppedEntries":1}`)
	appended, err := s.Append(context.Background(), capabilityport.AppendParams{
		Writer:   writer,
		Items:    nil,
		Counters: counters,
		GivenUp:  nil,
	})
	if err != nil || !appended.Saved || store.counters[writer].WriteFailures != 2 || store.appends != 0 {
		t.Fatal(appended, err)
	}
	store.failSave = true
	if flushed, err := s.Flush(context.Background(), capabilityport.FlushParams{
		Writer:   writer,
		Counters: counters,
	}); err != nil || flushed {
		t.Fatal(flushed, err)
	}
	store.failSave = false
	for _, command := range []struct {
		writer   string
		counters []byte
	}{{"../x", counters}, {writer, []byte("{")}} {
		if flushed, _ := s.Flush(context.Background(), capabilityport.FlushParams{
			Writer:   command.writer,
			Counters: command.counters,
		}); flushed {
			t.Error("stored", command)
		}
	}
	if flushed, _ := s.Flush(context.Background(), capabilityport.FlushParams{
		Writer:   "",
		Counters: nil,
	}); !flushed {
		t.Fatal("nothing to store failed")
	}
}

// The disk fails for a moment over a row nothing else will ever say, then
// recovers: the loss is owed until it is stored, so a restart still knows of it.
func TestALossTheDiskWouldNotTakeStaysOwed(t *testing.T) {
	for name, later := range map[string]func(*testing.T, *Capability){
		"a later append": func(t *testing.T, s *Capability) { appended(t, s, entry(t, 2, nil)) },
		"an empty one":   func(t *testing.T, s *Capability) { appended(t, s) },
		"the runner": func(t *testing.T, s *Capability) {
			if _, err := s.Observe(context.Background()); err != nil {
				t.Fatal(err)
			}
		},
		"the notice of a command": func(_ *testing.T, s *Capability) { s.appendOwn(audit.Entry{}) },
		"the closing flush":       func(*testing.T, *Capability) {},
	} {
		t.Run(name, func(t *testing.T) {
			ctx := context.Background()
			s, store, now := composed(t)
			store.fail, store.failSave = true, true
			if got := appended(t, s, entry(t, 1, map[string]any{"outcome": "pending"})); !slices.Equal(got, []string{audit.AppendUnknown}) {
				t.Fatal(got)
			}
			store.fail = false
			if flushed, err := s.Flush(ctx, capabilityport.FlushParams{
				Writer:   "",
				Counters: nil,
			}); err != nil || flushed {
				t.Fatal("confirmed a count that is still owed", flushed, err)
			}
			store.failSave = false
			later(t, s)
			if name != "the closing flush" && store.counters["owner"].UnrecordedUncertainEntries != 1 {
				t.Fatal("still owed", store.counters)
			}
			if flushed, err := s.Flush(ctx, capabilityport.FlushParams{
				Writer:   writer,
				Counters: []byte(`{"writeFailures":0}`),
			}); err != nil || !flushed {
				t.Fatal(flushed, err)
			}
			if got := store.counters["owner"]; got.WriteFailures != 1 || got.DroppedEntries != 1 || got.UnrecordedUncertainEntries != 1 {
				t.Fatalf("%+v", got)
			}
			store.writer = "next"
			restarted := New(Deps{
				Repository: store,
				Clock:      now,
				Limits:     audit.Kept,
				Gate:       &sync.Mutex{},
			})
			if _, err := restarted.Label(ctx, capabilityport.LabelParams{
				Set:        true,
				Workspaces: []audit.Label{{WorkspaceID: "ws", Label: "Project"}},
			}); err != nil {
				t.Fatal(err)
			}
			if got := looked(t, restarted, nil); got.Status != audit.Incomplete {
				t.Fatal(got)
			}
		})
	}
}
