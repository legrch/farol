// Package lifetime is the one opening of a profile's Task lifetime in an engine
// run, the scratch its clients work in and the one end of both.
package lifetime

import (
	"context"
	"time"

	"github.com/legrch/farol/apps/engine/kernel/app/pkg/gate"
	capabilityport "github.com/legrch/farol/apps/engine/modules/task/app/ports/capability"
	repoport "github.com/legrch/farol/apps/engine/modules/task/app/ports/repo"
)

// Capability is the one Task lifetime of an engine run and the scratch it works in.
// The handoff opens each on first use and every later call is answered the same
// one, so the journal is opened once. The run ends it once, after the last
// handoff call.
type Capability struct {
	directory repoport.ScratchDirectory
	open      func() (capabilityport.Profile, error)
	timeout   func(context.Context, time.Duration) (context.Context, context.CancelFunc)
	now       func() time.Time

	// mu guards the rest.
	mu gate.Lock
	// opening is closed once lifetime and err hold the answer of the one
	// opening. Nothing is opened under mu: a filesystem that stalls must not
	// hold the end of the run.
	opening  chan struct{}
	lifetime capabilityport.Profile
	err      error
	ended    bool
	// abandoned says that Retire stopped waiting for the opening, so whoever
	// opens ends what arrives.
	abandoned bool
	// left is set when a lifetime did not end cleanly: a client of it may run on.
	// undrained is set when a call did not return: it may still use the scratch.
	left      bool
	undrained bool

	// scratching is closed once scratch and missing are answered. The release
	// takes it, and unreleased keeps what that release came to.
	scratching chan struct{}
	scratch    repoport.Scratch
	missing    error
	unreleased error
}

var _ capabilityport.Lifetime = (*Capability)(nil)

// New opens nothing. timeout is context.WithTimeout and now time.Now,
// injected because this layer may not reach them.
func New(directory repoport.ScratchDirectory, open func() (capabilityport.Profile, error), timeout func(context.Context, time.Duration) (context.Context, context.CancelFunc), now func() time.Time) *Capability {
	return &Capability{
		directory: directory,
		open:      open,
		timeout:   timeout,
		now:       now,
		mu:        gate.New(),
	}
}
