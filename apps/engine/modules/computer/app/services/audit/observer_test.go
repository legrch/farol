package audit

import (
	"context"
	"testing"
	"time"

	"github.com/legrch/farol/apps/engine/modules/computer/domain/audit"
)

type ends struct {
	fact  audit.Fact
	found bool
	reads int
	then  func()
}

func (e *ends) ProcessEnd(context.Context, audit.Reference) (audit.Fact, bool) {
	e.reads++
	if e.then != nil {
		e.then()
	}
	return e.fact, e.found
}

func observe(t *testing.T, s *Service, ctx context.Context) string {
	t.Helper()
	result, err := s.Observe(ctx, ObserveCommand{})
	if err != nil {
		t.Fatal(err)
	}
	return result.Recorded
}

func TestTheEndOfAStartedProcessIsAppended(t *testing.T) {
	s, store, now := composed(t)
	source := &ends{}
	s.Ends = source
	appended(t, s, startedEntry(t, 1))
	ctx := context.Background()
	if observe(t, s, ctx) != "" || source.reads != 1 || observe(t, s, ctx) != "" || source.reads != 1 {
		t.Fatal("no backoff", source.reads)
	}
	now.now = now.now.Add(time.Minute)
	source.fact, source.found = ended(), true
	if got := observe(t, s, ctx); got != "recorded" || len(store.entries) != 2 {
		t.Fatal(got, len(store.entries))
	}
	now.now = now.now.Add(time.Hour)
	if observe(t, s, ctx) != "" || source.reads != 2 {
		t.Fatal("read an ended process", source.reads)
	}
}

func TestACrossedReadOrAnEndingRunWritesNothingAndIsNotRepeated(t *testing.T) {
	for _, name := range []string{"crossed", "ending"} {
		s, store, now := composed(t)
		ctx, cancel := context.WithCancel(context.Background())
		source := &ends{fact: ended(), found: true}
		if name == "crossed" {
			source.fact.RuntimeID = "previous"
		} else {
			source.then = cancel
		}
		s.Ends = source
		appended(t, s, startedEntry(t, 1))
		if observe(t, s, ctx) != "" || len(store.entries) != 1 {
			t.Fatal(name)
		}
		now.now = now.now.Add(time.Hour)
		source.then = nil
		if observe(t, s, context.Background()) != "" || source.reads != 1 {
			t.Fatal(name, "read again")
		}
		cancel()
	}
}

func TestRetentionRunsOnceADayEvenWithNoProcesses(t *testing.T) {
	s, store, now := composed(t)
	ctx := context.Background()
	observe(t, s, ctx)
	observe(t, s, ctx)
	now.now = now.now.Add(25 * time.Hour)
	observe(t, s, ctx)
	if store.pruned != 2 {
		t.Fatal(store.pruned)
	}
}

func TestTheTurnsOfAQuietLogReadItOnce(t *testing.T) {
	s, store, now := composed(t)
	source := &ends{}
	s.Ends = source
	// An hour of turns, and how often they read the log.
	hour := func() int {
		before := store.reads
		for range 2400 {
			observe(t, s, context.Background())
			now.now = now.now.Add(1500 * time.Millisecond)
		}
		return store.reads - before
	}
	if first, next := hour(), hour(); first != 1 || next != 0 {
		t.Fatal("an unused log was read", first, next)
	}
	// A running command's end is still looked for, from what was read of its start.
	appended(t, s, startedEntry(t, 1))
	if got := hour(); got != 1 || source.reads == 0 {
		t.Fatal("a running command", got, source.reads)
	}
	source.fact, source.found = ended(), true
	now.now = now.now.Add(time.Hour)
	before := source.reads
	if got := observe(t, s, context.Background()); got != "recorded" || source.reads != before+1 {
		t.Fatal("its end", got, source.reads-before)
	}
	if next, later := hour(), hour(); next != 1 || later != 0 {
		t.Fatal("after its end", next, later)
	}
}

// Only a log that read whole is remembered: damage that clears without a write,
// as a fragment completed by another process does, is seen on the next turn.
func TestALogThatDidNotReadWholeIsReadAgain(t *testing.T) {
	s, store, _ := composed(t)
	source := &ends{fact: ended(), found: true}
	s.Ends = source
	appended(t, s, startedEntry(t, 1))
	ctx := context.Background()
	store.incomplete = true
	before := store.reads
	if observe(t, s, ctx) != "" || store.reads != before+1 {
		t.Fatal("an incomplete log", store.reads-before)
	}
	store.incomplete, store.corrupt = false, 1
	if observe(t, s, ctx) != "" || store.reads != before+2 {
		t.Fatal("a corrupt log after an incomplete one", store.reads-before)
	}
	if observe(t, s, ctx) != "" || store.reads != before+3 || source.reads != 0 {
		t.Fatal("a corrupt log", store.reads-before, source.reads)
	}
	store.corrupt = 0
	if got := observe(t, s, ctx); got != "recorded" || source.reads != 1 {
		t.Fatal("once whole", got, source.reads)
	}
}

// An end whose write was not confirmed leaves nothing remembered of the log,
// whether or not the line reached it, and is never written again.
func TestAnUncertainEndIsReadAfreshAndNotWrittenAgain(t *testing.T) {
	for _, name := range []string{"refused", "lost"} {
		s, store, now := composed(t)
		source := &ends{fact: ended(), found: true}
		s.Ends = source
		appended(t, s, startedEntry(t, 1))
		store.fail, store.lose = name == "refused", name == "lost"
		if got := observe(t, s, context.Background()); got != "unknown" {
			t.Fatal(name, got)
		}
		store.fail, store.lose = false, false
		reads, appends := store.reads, store.appends
		now.now = now.now.Add(time.Hour)
		if got := observe(t, s, context.Background()); got != "" || store.reads != reads+1 {
			t.Fatal(name, "not read again", got, store.reads-reads)
		}
		if store.appends != appends || source.reads != 1 {
			t.Fatal(name, "written again", store.appends-appends, source.reads)
		}
	}
}

// A damaged line can hold the end only of a process started before it.
func TestADamagedLineDoesNotStopTheEndsOfLaterStarts(t *testing.T) {
	s, store, _ := composed(t)
	s.Ends = &ends{fact: ended(), found: true}
	appended(t, s, startedEntry(t, 1))
	store.corrupt = 1
	store.undamaged = map[string]bool{store.entries[0].ID: true}
	if got := observe(t, s, context.Background()); got != "recorded" || len(store.entries) != 2 {
		t.Fatal(got, len(store.entries))
	}
}

// Where no start is proven later than the damage, no process is even asked for
// its end.
func TestADamagedLineStopsTheObservationOfEarlierStarts(t *testing.T) {
	s, store, _ := composed(t)
	source := &ends{fact: ended(), found: true}
	s.Ends = source
	appended(t, s, startedEntry(t, 1))
	store.corrupt = 1
	store.undamaged = map[string]bool{}
	if got := observe(t, s, context.Background()); got != "" || len(store.entries) != 1 || source.reads != 0 {
		t.Fatal(got, len(store.entries), source.reads)
	}
}
