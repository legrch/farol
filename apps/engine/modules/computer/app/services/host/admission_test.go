package host

import (
	"context"
	"strconv"
	"sync"
	"sync/atomic"
	"testing"
)

func enter(t *testing.T, s *Service, operation string, kind Kind) Admission {
	t.Helper()
	result, err := s.Enter(context.Background(), EnterCommand{Operation: operation, Kind: kind})
	if err != nil {
		t.Fatal(err)
	}
	return result.Admission
}

func leave(t *testing.T, s *Service, operation string) {
	t.Helper()
	if _, err := s.Leave(context.Background(), LeaveCommand{Operation: operation}); err != nil {
		t.Fatal(err)
	}
}

func quiet(t *testing.T, s *Service) func() {
	t.Helper()
	result, err := s.Quiet(context.Background(), QuietCommand{})
	if err != nil {
		t.Fatal(err)
	}
	return result.Release
}

func TestAKindIsUnderWayWhileAnyEntryOfItIs(t *testing.T) {
	s := open(t)
	enter(t, s, "one", ChatTask)
	enter(t, s, "two", CodexTask)
	enter(t, s, "three", CodexTask)
	if got := facts(t, s); !got.Task || got.Editing {
		t.Fatalf("%+v", got)
	}
	leave(t, s, "one")
	leave(t, s, "two")
	if !facts(t, s).Task {
		t.Fatal("one task is left")
	}
	leave(t, s, "three")
	leave(t, s, "three")
	leave(t, s, "never entered")
	enter(t, s, "edit", Edit)
	if got := facts(t, s); got.Task || !got.Editing {
		t.Fatalf("%+v", got)
	}
}

// The answer to an entry may be lost: asked again it is the same entry, even
// after admission closed.
func TestTheSameOperationIsTheSameEntry(t *testing.T) {
	s := open(t)
	for range 2 {
		if got := enter(t, s, "one", ChatTask); got != Entered {
			t.Fatal(got)
		}
	}
	if got := enter(t, s, "one", Edit); got != Conflict {
		t.Fatal(got)
	}
	push(t, s, 2, Snapshot{Quit: true})
	if got := enter(t, s, "one", ChatTask); got != Entered {
		t.Fatal(got)
	}
	if got := enter(t, s, "two", ChatTask); got != Closed {
		t.Fatal(got)
	}
	leave(t, s, "one")
	if facts(t, s).Task {
		t.Fatal("entered twice")
	}
}

func TestQuietStandsOnlyOverNothingUnderWay(t *testing.T) {
	for name, under := range map[string]func(*Service){
		"a task":    func(s *Service) { enter(t, s, "one", ChatTask) },
		"an edit":   func(s *Service) { enter(t, s, "one", Edit) },
		"an Agent":  func(s *Service) { push(t, s, 2, Snapshot{Agent: true}) },
		"configure": func(s *Service) { push(t, s, 2, Snapshot{Configuring: true}) },
		"Quit":      func(s *Service) { push(t, s, 2, Snapshot{Quit: true}) },
		"an update": func(s *Service) { push(t, s, 2, Snapshot{Update: true}) },
	} {
		s := open(t)
		under(s)
		if quiet(t, s) != nil {
			t.Fatal(name)
		}
	}
}

// An update asks as it closes the desktop or after a Quit closed it, and the
// desktop answers for an Agent. What is entered, a configuration request and
// facts that nobody told keep it back all the same.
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
		"an Agent":           {snapshot: Snapshot{Agent: true}},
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

func TestNothingEntersWhileAQuietStands(t *testing.T) {
	s := open(t)
	first, second := quiet(t, s), quiet(t, s)
	for _, kind := range []Kind{ChatTask, CodexTask, Edit} {
		if got := enter(t, s, "one", kind); got != Busy {
			t.Fatal(got)
		}
	}
	if got := facts(t, s); got.Task || got.Editing {
		t.Fatalf("a busy entry entered: %+v", got)
	}
	first()
	first()
	if got := enter(t, s, "one", ChatTask); got != Busy {
		t.Fatal("one release ended two quiets", got)
	}
	second()
	if got := enter(t, s, "one", ChatTask); got != Entered {
		t.Fatal(got)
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
