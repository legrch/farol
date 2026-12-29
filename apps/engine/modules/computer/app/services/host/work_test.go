package host

import (
	"context"
	"sync"
	"sync/atomic"
	"testing"
)

// Work races the quiet of an update: none begins beside one that stands.
func TestWorkRacingTheQuietOfAnUpdate(t *testing.T) {
	s := open(t)
	var under, broken, worked, held atomic.Int64
	var racing sync.WaitGroup
	for range 16 {
		racing.Add(2)
		go func() {
			defer racing.Done()
			for range 200 {
				result, _ := s.Work(context.Background(), WorkCommand{})
				if result.Leave == nil {
					continue
				}
				worked.Add(1)
				under.Add(1)
				under.Add(-1)
				result.Leave()
			}
		}()
		go func() {
			defer racing.Done()
			for range 200 {
				result, _ := s.Quiet(context.Background(), QuietCommand{Update: true})
				if result.Release == nil {
					continue
				}
				held.Add(1)
				if under.Load() != 0 {
					broken.Add(1)
				}
				result.Release()
			}
		}()
	}
	racing.Wait()
	if broken.Load() != 0 || asked(t, s) == nil {
		t.Fatal(broken.Load(), worked.Load(), held.Load())
	}
}
