package audit

import (
	"context"
	"testing"
	"time"

	"github.com/legrch/farol/modules/computer/domain/audit"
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
