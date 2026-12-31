package host

import (
	"strconv"
	"sync"
	"sync/atomic"
	"testing"

	"github.com/legrch/farol/apps/engine/modules/computer/domain/host"
)

func TestQuietStandsOnlyOverNothingUnderWay(t *testing.T) {
	for name, under := range map[string]func(*Capability){
		"a task":    func(c *Capability) { c.Enter("one", host.ChatTask) },
		"an edit":   func(c *Capability) { c.Enter("one", host.Edit) },
		"configure": func(c *Capability) { c.Push(2, host.Snapshot{Configuring: true}) },
		"Quit":      func(c *Capability) { c.Push(2, host.Snapshot{Quit: true}) },
	} {
		c := open(t)
		under(c)
		if release, ok := c.Quiet(); ok || release != nil {
			t.Fatal(name)
		}
	}
}

// Entries race the quiet from many goroutines: a quiet that stands never has
// anything entered beside it.
func TestEntriesRacingTheQuiet(t *testing.T) {
	c := open(t)
	var under, stands, broken atomic.Int64
	var work sync.WaitGroup
	for worker := range 16 {
		work.Add(2)
		go func() {
			defer work.Done()
			for round := range 200 {
				operation := strconv.Itoa(worker) + "/" + strconv.Itoa(round)
				if c.Enter(operation, host.ChatTask) != host.Recorded {
					continue
				}
				under.Add(1)
				if stands.Load() != 0 {
					broken.Add(1)
				}
				under.Add(-1)
				c.Leave(operation)
			}
		}()
		go func() {
			defer work.Done()
			for range 200 {
				release, ok := c.Quiet()
				if !ok {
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
	if _, ok := c.Quiet(); broken.Load() != 0 || c.Facts().Task || !ok {
		t.Fatal(broken.Load(), c.Facts())
	}
}
