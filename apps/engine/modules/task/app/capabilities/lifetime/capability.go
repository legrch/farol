// Package lifetime is the one opening of a profile's Task lifetime in an engine
// run, the scratch its clients work in and the one end of both.
package lifetime

import (
	"context"
	"time"

	"github.com/legrch/farol/apps/engine/modules/task/app/ports/capability"
	"github.com/legrch/farol/apps/engine/modules/task/app/ports/store"
)

// gate is a lock held by filling it.
type gate chan struct{}

func (g gate) lock() {
	g <- struct{}{}
}

func (g gate) unlock() {
	<-g
}

// Capability is the one Task lifetime of an engine run and the scratch it works in.
// The handoff opens each on first use and every later call is answered the same
// one, so the journal is opened once. The run ends it once, after the last
// handoff call.
type Capability struct {
	directory store.ScratchDirectory
	open      func() (capability.Profile, error)
	timeout   func(context.Context, time.Duration) (context.Context, context.CancelFunc)
	now       func() time.Time

	// mu guards the rest.
	mu gate
	// opening is closed once lifetime and err hold the answer of the one
	// opening. Nothing is opened under mu: a filesystem that stalls must not
	// hold the end of the run.
	opening  chan struct{}
	lifetime capability.Profile
	err      error
	ended    bool
	// abandoned says that Retire stopped waiting for the opening, so whoever
	// opens ends what arrives.
	abandoned bool
	// left is set when a lifetime did not end cleanly: a client of it may run on.
	// undrained is set when a call did not return: it may still use the scratch.
	left, undrained bool

	// scratching is closed once scratch and missing are answered. The release
	// takes it, and unreleased keeps what that release came to.
	scratching chan struct{}
	scratch    store.Scratch
	missing    error
	unreleased error
}

var _ capability.Lifetime = (*Capability)(nil)

// New opens nothing. timeout is context.WithTimeout and now time.Now,
// injected because this layer may not reach them.
func New(directory store.ScratchDirectory, open func() (capability.Profile, error), timeout func(context.Context, time.Duration) (context.Context, context.CancelFunc), now func() time.Time) *Capability {
	return &Capability{directory: directory, open: open, timeout: timeout, now: now, mu: make(gate, 1)}
}

// await is true once done is closed. One already closed wins over an ended ctx.
func await(ctx context.Context, done <-chan struct{}) bool {
	if closed(done) {
		return true
	}
	select {
	case <-done:
		return true
	case <-ctx.Done():
		return closed(done)
	}
}

func closed(done <-chan struct{}) bool {
	select {
	case <-done:
		return true
	default:
		return false
	}
}
