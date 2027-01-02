package settings

import (
	"time"

	clientport "github.com/legrch/farol/apps/engine/modules/computer/app/ports/client"
	repoport "github.com/legrch/farol/apps/engine/modules/computer/app/ports/repo"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/reduction"
)

// The disk under the mark may hang, and what the owner takes away may not wait
// for it. So each call to the mark runs beside its caller, which waits for a
// moment; then the mark counts as not written, or as not known. One call is under
// way at a time: a late end can neither bring an older mark over a newer one nor
// remove a newer one, as the newer one is not written before it.

// markLimit is how long a caller waits for the mark.
const markLimit = 2 * time.Second

// mark is what is known of the mark on the disk. The holder of the turn is its
// only caller, so it has no lock.
type mark struct {
	port   repoport.HeldMark
	timers clientport.Timers
	// recalled says that the mark was asked what it holds, onDisk what it was last
	// given to say, and recorded that it does.
	recalled bool
	recorded bool
	onDisk   reduction.HeldAccess
	// marking is the call to the mark that is under way, or not yet taken in.
	marking *marking
}

// marking is one call to the mark. The call writes into it alone, and closes over
// as it ends; from there on the holder of the turn reads it.
type marking struct {
	// reading says that it asks what the mark holds, and does not change it.
	reading bool
	held    reduction.HeldAccess
	err     error
	over    chan struct{}
}

// call runs one call to the mark and waits for its end within the limit. No other
// call is under way.
func (m *mark) call(under *marking, run func(*marking)) {
	under.over = make(chan struct{})
	m.marking = under
	expired, stop := m.timers.Timer(markLimit)
	defer stop()
	go func() {
		defer close(under.over)
		run(under)
	}()
	select {
	case <-under.over:
	case <-expired:
	}
}

// collect takes in the call that ended since, and reports as idle that none is
// under way. read says that the call taken in was a reading, and found is then
// what it answered.
func (m *mark) collect() (found reduction.HeldAccess, read, idle bool) {
	if m.marking == nil {
		return reduction.HeldAccess{}, false, true
	}
	select {
	case <-m.marking.over:
	default:
		return reduction.HeldAccess{}, false, false
	}
	ended := m.marking
	m.marking = nil
	m.onDisk, m.recorded = ended.held, ended.err == nil
	if ended.reading {
		return ended.held, true, true
	}
	return reduction.HeldAccess{}, false, true
}

// recall asks the mark what it holds, the first time it is called, and answers as
// collect does. Later calls ask nothing and report idle.
func (m *mark) recall() (found reduction.HeldAccess, read, idle bool) {
	if m.recalled {
		return reduction.HeldAccess{}, false, true
	}
	m.recalled, m.recorded = true, false
	port := m.port
	m.call(&marking{reading: true}, func(under *marking) { under.held = port.ReadHeld() })
	return m.collect()
}

// record has the mark hold exactly held, and writes nothing where it holds it
// already. Where an earlier call is not yet taken in nothing is written and
// nobody waits.
func (m *mark) record(held reduction.HeldAccess) {
	if m.recorded && m.onDisk.Same(held) {
		return
	}
	m.recorded = false
	if m.marking != nil {
		return
	}
	port := m.port
	m.call(&marking{held: held}, func(under *marking) {
		if under.held.None() {
			// One that stays where it is says that nothing is held.
			if under.err = port.DeleteHeld(); under.err == nil {
				return
			}
		}
		under.err = port.SaveHeld(under.held)
	})
	// A write that ended finds nothing.
	m.collect()
}
