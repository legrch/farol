package settings

import (
	"slices"
	"testing"
	"testing/synctest"
	"time"

	"github.com/legrch/farol/apps/engine/modules/computer/domain/reduction"
)

func markOf(port *markDisk) mark {
	return mark{
		port:   port,
		timers: systemTimers{},
	}
}

// The mark is asked once what it holds, and written only where it does not say
// that already. Nothing held ends it.
func TestTheMarkIsReadOnceAndWrittenOnlyWhereItDiffers(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		unknown := reduction.HeldAccess{Unknown: true}
		port := &markDisk{held: unknown}
		m := markOf(port)
		if found, read, idle := m.recall(); !read || !idle || !found.Same(unknown) {
			t.Fatal(found, read, idle)
		}
		if _, read, idle := m.recall(); read || !idle {
			t.Fatal("asked again", read, idle)
		}
		m.record(unknown)
		m.record(reduction.HeldAccess{})
		if want := []string{"remove"}; !slices.Equal(port.asked, want) || !m.recorded || !port.held.None() {
			t.Fatal(port.asked, m.recorded, port.held)
		}
		port.write = errPort
		m.record(unknown)
		if m.recorded {
			t.Fatal("a failed write counts")
		}
	})
}

// A call that hangs is waited for within the limit. Nothing is written beside it,
// and a reading that ends late is answered by the next collection.
func TestNothingIsWrittenBesideAMarkThatHangs(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		unknown := reduction.HeldAccess{Unknown: true}
		port := &markDisk{held: unknown}
		release := port.hangs("read")
		m := markOf(port)
		began := time.Now()
		if _, read, idle := m.recall(); read || idle || time.Since(began) != markLimit {
			t.Fatal(read, idle, time.Since(began))
		}
		m.record(reduction.HeldAccess{})
		if time.Since(began) != markLimit || m.recorded {
			t.Fatal("waited or recorded", time.Since(began), m.recorded)
		}
		release()
		synctest.Wait()
		if found, read, idle := m.collect(); !read || !idle || !found.Same(unknown) || !port.held.Same(unknown) {
			t.Fatal(found, read, idle, port.held)
		}
	})
}
