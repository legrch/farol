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
	return s.acquireQuiet()
}

func TestQuietStandsOnlyOverNothingUnderWay(t *testing.T) {
	for name, under := range map[string]func(*Service){
		"a task":    func(s *Service) { enter(t, s, "one", chatTask) },
		"an edit":   func(s *Service) { enter(t, s, "one", edit) },
		"configure": func(s *Service) { push(t, s, 2, Snapshot{Configuring: true}) },
		"Quit":      func(s *Service) { push(t, s, 2, Snapshot{Quit: true}) },
	} {
		s := open(t)
		under(s)
		if quiet(t, s) != nil {
			t.Fatal(name)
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
				result, _ := s.Enter(context.Background(), EnterCommand{Operation: operation, Kind: chatTask})
				if result.Admission != recorded {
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
				release := s.acquireQuiet()
				if release == nil {
					continue
				}
				stands.Add(1)
				if under.Load() != 0 {
					broken.Add(1)
				}
				stands.Add(-1)
				release()
			}
		}()
	}
	work.Wait()
	if broken.Load() != 0 || facts(t, s).Task || quiet(t, s) == nil {
		t.Fatal(broken.Load(), facts(t, s))
	}
}
