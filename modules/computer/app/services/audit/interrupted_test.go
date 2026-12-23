package audit

import (
	"context"
	"sync"
	"testing"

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
	if recorded != 1 || len(store.entries) != 1 || !audit.Noticed(store.entries) {
		t.Fatal(recorded, len(store.entries))
	}
	// A later run finds it in the retained log.
	if result, err := noticing(store).Notice(context.Background(), NoticeCommand{}); err != nil || result.Recorded || store.appends != 1 {
		t.Fatal(result, err, store.appends)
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
