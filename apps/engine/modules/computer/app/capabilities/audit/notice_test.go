package audit

import (
	"context"
	"sync"
	"testing"
	"time"

	"github.com/legrch/farol/apps/engine/modules/computer/domain/audit"
)

func noticing(store *memory) *Capability {
	return New(Deps{
		Repository: store,
		Clock:      &clock{start},
		Limits:     audit.Kept,
		Generation: "generation",
		Gate:       &sync.Mutex{},
	})
}

func TestTheNoticeOfAnInterruptedCommandIsWrittenOnce(t *testing.T) {
	store := &memory{}
	s := noticing(store)
	var written sync.WaitGroup
	results := make(chan bool, 4)
	for range 4 {
		written.Add(1)
		go func() {
			defer written.Done()
			recorded, err := s.Notice(context.Background())
			results <- err == nil && recorded
		}()
	}
	written.Wait()
	recorded := 0
	for range 4 {
		if <-results {
			recorded++
		}
	}
	if recorded != 1 || len(store.entries) != 1 || !audit.Noticed(store.entries) {
		t.Fatal(recorded, len(store.entries))
	}
	// A later run finds it in the retained log.
	if recorded2, err := noticing(store).Notice(context.Background()); err != nil || recorded2 || store.appends != 1 {
		t.Fatal(recorded2, err, store.appends)
	}
}

// told starts a new owner over the retained log, as every launch does, and
// returns how many notices it wrote. A second question of it never writes one.
func told(t *testing.T, store *memory, now time.Time, commands map[string]time.Time) int {
	t.Helper()
	s := New(Deps{
		Repository:  store,
		Clock:       &clock{now},
		Limits:      audit.Kept,
		Generation:  "generation",
		Gate:        &sync.Mutex{},
		Interrupted: interruptedWrites(func() map[string]time.Time { return commands }),
	})
	before := len(store.entries)
	first, err := s.Notice(context.Background())
	written := len(store.entries) - before
	if err != nil || first != (written > 0) {
		t.Fatal(first, err, written)
	}
	if again, err := s.Notice(context.Background()); err != nil || again || len(store.entries)-before != written {
		t.Fatal("told twice by one launch", again, err)
	}
	return written
}

// Each command that nobody can tell about gets its notice, though the notice of
// an earlier one is still in the log, and gets it once, whatever the clock did.
func TestEveryInterruptedCommandIsNoticedOnce(t *testing.T) {
	const day = 24 * time.Hour
	type began = map[string]time.Duration
	type run struct {
		at       time.Duration
		commands began
		want     int
	}
	for name, runs := range map[string][]run{
		"a later command": {
			{0, began{"a": -time.Minute}, 1},
			{time.Hour, began{"a": -time.Minute}, 0},
			{2 * time.Hour, began{
				"a": -time.Minute,
				"b": time.Hour,
			}, 1}},
		"two at once, then one is settled": {
			{0, began{
				"a": -time.Minute,
				"b": -time.Minute,
			}, 2},
			{time.Hour, began{"b": -time.Minute}, 0},
			{2 * time.Hour, nil, 0}},
		"noticed, the clock set back, then a new command": {
			{2 * time.Hour, began{"a": time.Hour}, 1},
			{6 * time.Minute, began{
				"a": time.Hour,
				"b": 5 * time.Minute,
			}, 1}},
		"begun at a time to come, noticed, then that time passes": {
			{5 * time.Minute, began{"a": time.Hour}, 1},
			{2 * time.Hour, began{"a": time.Hour}, 0}},
		"older than the log keeps": {
			{0, began{
				"a": -40 * day,
				"b": -50 * day,
			}, 1},
			{time.Hour, began{
				"a": -40 * day,
				"b": -50 * day,
			}, 0}},
		"an old and a new one": {
			{0, began{
				"a": -40 * day,
				"b": -time.Hour,
			}, 1},
			{time.Hour, began{
				"a": -40 * day,
				"b": -time.Hour,
			}, 0}},
	} {
		t.Run(name, func(t *testing.T) {
			store := &memory{}
			for n, r := range runs {
				commands := map[string]time.Time{}
				for key, at := range r.commands {
					commands[key] = start.Add(at)
				}
				if written := told(t, store, start.Add(r.at), commands); written != r.want {
					t.Fatal("run", n, "wrote", written, "not", r.want)
				}
			}
		})
	}
}

// A notice of an earlier version names no command: it stands for each one that
// began before it.
func TestANoticeOfAnEarlierVersionStandsForWhatBeganBefore(t *testing.T) {
	store := &memory{entries: []audit.Entry{audit.Interrupted("00000000-0000-4000-8000-000000000001", start.UnixMilli())}}
	commands := map[string]time.Time{
		"a": start.Add(-time.Minute),
		"b": start.Add(48 * time.Hour),
	}
	if written := told(t, store, start.Add(time.Hour), commands); written != 0 {
		t.Fatal(written)
	}
	commands["c"] = start.Add(30 * time.Minute)
	if written := told(t, store, start.Add(time.Hour), commands); written != 1 {
		t.Fatal(written)
	}
}

func TestALogThatWasNotReadWholeGetsNoNotice(t *testing.T) {
	store := &memory{incomplete: true}
	recorded, err := noticing(store).Notice(context.Background())
	if err != nil || recorded || store.appends != 0 {
		t.Fatal(recorded, err, store.appends)
	}
}

func TestALostNoticeIsCountedAsUncertainAndNotWrittenAgain(t *testing.T) {
	store := &memory{lose: true}
	s := noticing(store)
	recorded, err := s.Notice(context.Background())
	counted := store.counters["owner"]
	if err != nil || recorded || store.appends != 1 || counted.WriteFailures != 1 || counted.DroppedEntries != 1 || counted.UnrecordedUncertainEntries != 1 {
		t.Fatal(recorded, err, store.appends, counted)
	}
}

type interruptedWrites func() map[string]time.Time

func (f interruptedWrites) UnsettledWrites() map[string]time.Time {
	return f()
}
