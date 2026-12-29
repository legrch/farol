package host

import (
	"context"
	"strconv"
	"sync"
	"sync/atomic"
	"testing"
)

// An update asks as it closes the desktop or after a Quit closed it. What is
// entered, a configuration request and facts that nobody told keep it back all the same.
func TestTheQuietOfAnUpdate(t *testing.T) {
	asks := func(s *Service) func() {
		t.Helper()
		result, err := s.Quiet(context.Background(), QuietCommand{Update: true})
		if err != nil {
			t.Fatal(err)
		}
		return result.Release
	}
	if asks(New(Dependencies{})) != nil {
		t.Fatal("quiet before the first push")
	}
	for name, row := range map[string]struct {
		snapshot Snapshot
		entered  Kind
		waits    bool
	}{
		"a ChatGPT task":     {entered: ChatTask, waits: true},
		"a Codex host task":  {entered: CodexTask, waits: true},
		"an edit":            {entered: Edit, waits: true},
		"a settings request": {snapshot: Snapshot{Configuring: true}, waits: true},
		"a Quit":             {snapshot: Snapshot{Quit: true}},
		"a task at Quit":     {snapshot: Snapshot{Quit: true}, entered: ChatTask, waits: true},
		"the update itself":  {snapshot: Snapshot{Update: true}},
	} {
		s := open(t)
		if row.entered != "" && enter(t, s, "one", row.entered) != Entered {
			t.Fatal(name)
		}
		push(t, s, 2, row.snapshot)
		// Quit alone never opens again.
		under, after := Busy, Entered
		if row.snapshot.Quit {
			under, after = Closed, Closed
		}
		release := asks(s)
		if (release == nil) != row.waits {
			t.Fatal(name)
		}
		push(t, s, 3, Snapshot{})
		if !row.waits {
			if got := enter(t, s, "two", ChatTask); got != under {
				t.Fatal(name, got)
			}
			release()
		}
		leave(t, s, "one")
		if got := enter(t, s, "two", ChatTask); got != after {
			t.Fatal("after", name, got)
		}
	}
}

// Entries race the quiet from many goroutines: a quiet that stands never has
// anything entered beside it.
func TestEntriesRacingTheQuiet(t *testing.T) {
	s := open(t)
	var under, stands, broken atomic.Int64
	var work sync.WaitGroup
	for worker := range 16 {
		work.Add(2)
		go func() {
			defer work.Done()
			for round := range 200 {
				operation := strconv.Itoa(worker) + "/" + strconv.Itoa(round)
				result, _ := s.Enter(context.Background(), EnterCommand{Operation: operation, Kind: ChatTask})
				if result.Admission != Entered {
					continue
				}
				under.Add(1)
				if stands.Load() != 0 {
					broken.Add(1)
				}
				under.Add(-1)
				_, _ = s.Leave(context.Background(), LeaveCommand{Operation: operation})
			}
		}()
		go func() {
			defer work.Done()
			for range 200 {
				result, _ := s.Quiet(context.Background(), QuietCommand{})
				if result.Release == nil {
					continue
				}
				stands.Add(1)
				if under.Load() != 0 {
					broken.Add(1)
				}
				stands.Add(-1)
				result.Release()
			}
		}()
	}
	work.Wait()
	if broken.Load() != 0 || facts(t, s).Task || quiet(t, s) == nil {
		t.Fatal(broken.Load(), facts(t, s))
	}
}
