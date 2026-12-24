package audit

import (
	"context"
	"sync"
	"testing"
	"time"

	"github.com/legrch/farol/modules/computer/domain/audit"
)

func noticing(store *memory) *Service {
	return New(Dependencies{Repository: store, Clock: &clock{start}, Limits: audit.Kept, Generation: "generation", Gate: &sync.Mutex{}})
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
			result, err := s.Notice(context.Background(), NoticeCommand{})
			results <- err == nil && result.Recorded
		}()
	}
	written.Wait()
	recorded := 0
	for range 4 {
		if <-results {
			recorded++
		}
	}
	if recorded != 1 || len(store.entries) != 1 || !audit.Noticed(store.entries, 0) {
		t.Fatal(recorded, len(store.entries))
	}
	// A later run finds it in the retained log.
	if result, err := noticing(store).Notice(context.Background(), NoticeCommand{}); err != nil || result.Recorded || store.appends != 1 {
		t.Fatal(result, err, store.appends)
	}
}

// Each command that nobody can tell about gets its notice, though the notice of
// an earlier one is still in the log.
func TestALaterInterruptedCommandIsNoticedAgain(t *testing.T) {
	store, now, began := &memory{}, &clock{start}, start.Add(-time.Minute)
	run := func(want bool) {
		t.Helper()
		// Every run is a new owner over the retained log.
		s := New(Dependencies{Repository: store, Clock: now, Limits: audit.Kept, Generation: "generation", Gate: &sync.Mutex{},
			Interrupted: func() time.Time { return began }})
		for _, recorded := range []bool{want, false} {
			if result, err := s.Notice(context.Background(), NoticeCommand{}); err != nil || result.Recorded != recorded {
				t.Fatal(result, err, store.appends)
			}
		}
	}
	run(true)
	now.now = start.Add(time.Hour)
	run(false)
	began = start.Add(time.Minute)
	run(true)
	now.now = start.Add(2 * time.Hour)
	run(false)
	// Nothing interrupted that the journal knows, then a time that is yet to come.
	began = time.Time{}
	run(false)
	began = start.Add(24 * time.Hour)
	run(false)
	if store.appends != 2 {
		t.Fatal(store.appends)
	}
}

func TestALogThatWasNotReadWholeGetsNoNotice(t *testing.T) {
	store := &memory{incomplete: true}
	result, err := noticing(store).Notice(context.Background(), NoticeCommand{})
	if err != nil || result.Recorded || store.appends != 0 {
		t.Fatal(result, err, store.appends)
	}
}

func TestALostNoticeIsCountedAsUncertainAndNotWrittenAgain(t *testing.T) {
	store := &memory{lose: true}
	s := noticing(store)
	result, err := s.Notice(context.Background(), NoticeCommand{})
	counted := store.counters["owner"]
	if err != nil || result.Recorded || store.appends != 1 || counted.WriteFailures != 1 || counted.DroppedEntries != 1 || counted.UnrecordedUncertainEntries != 1 {
		t.Fatal(result, err, store.appends, counted)
	}
}
