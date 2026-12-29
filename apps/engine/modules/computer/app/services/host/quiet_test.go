package host

import (
	"context"
	"strconv"
	"sync"
	"sync/atomic"
	"testing"
)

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
