// Package host is the one owner, in memory, of what only the desktop knows:
// whether it admits anything, whether a configuration request is under way,
// which tasks and edits are under way, and what a start needs of the running
// app. The desktop pushes the whole of its part with a counter, and enters and
// leaves each task and edit. The Go owners ask here instead of asking the
// desktop.
//
// Until the first push every question is answered as the careful one. All of
// it ends with this process, as the desktop's own admissions end with theirs.
//
// Lock order: mu is a leaf. It guards memory alone and is held over no port
// call, so that it may be asked under any other lock, the settings turn
// included, and never waits behind an effect.
package host

import (
	"context"

	"github.com/legrch/farol/apps/engine/modules/computer/app/ports/capability"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/host"
)

var (
	_ capability.Admissions    = (*Capability)(nil)
	_ capability.StartDesktop  = (*Capability)(nil)
	_ capability.ResumeDesktop = (*Capability)(nil)
)

// gate is a lock held by filling it.
type gate chan struct{}

func (g gate) lock() {
	g <- struct{}{}
}

func (g gate) unlock() {
	<-g
}

// Capability is the one owner of the desktop's facts.
type Capability struct {
	// recheck confirms the running bundle before a connector start.
	recheck func(context.Context, string, string) error
	// mu guards the rest.
	mu gate
	// pushed: a first push was taken. counter is that of the newest one.
	pushed  bool
	counter uint64
	held    host.Snapshot
	// quit stays once any push said so.
	quit bool
	// entries are the tasks and edits under way, by the desktop's operation.
	entries map[string]host.Kind
	// quiet counts the drains that hold every task and edit off.
	quiet int
}

// New composes the owner. Nothing is known until the first push. recheck may be
// nil, which confirms nothing further.
func New(recheck func(context.Context, string, string) error) *Capability {
	return &Capability{recheck: recheck, mu: make(gate, 1), entries: map[string]host.Kind{}}
}

// closed reports that nothing is admitted. The caller holds mu.
func (c *Capability) closed() bool {
	return !c.pushed || c.quit
}

// once is a release that counts at its first call only.
func (c *Capability) once(release func()) func() {
	released := false
	return func() {
		c.mu.lock()
		defer c.mu.unlock()
		if !released {
			released = true
			release()
		}
	}
}
