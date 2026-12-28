package update

import (
	"github.com/legrch/farol/apps/engine/modules/release/app/ports/client"
	release "github.com/legrch/farol/apps/engine/modules/release/domain"
	rules "github.com/legrch/farol/apps/engine/modules/release/domain/update"
)

// Dependencies are what the one updater of an engine is built over.
type Dependencies struct {
	Clock  client.UpdateClock
	Timers client.UpdateTimers
	// Gate belongs to the updater alone.
	Gate release.StateGate
	// Keeper is asked right before an installation goes to the desktop.
	Keeper client.HelperKeeper
	// NewID names the updater, so that an offer of an earlier one is never taken
	// for its own.
	NewID func() (string, error)
}

// gate is a lock held by filling it.
type gate chan struct{}

func (g gate) lock()   { g <- struct{}{} }
func (g gate) unlock() { <-g }

// Lifetime keeps the one updater of an engine: the desktop opens it once with the
// ports it has, and it ends with the desktop's channel or with the engine.
type Lifetime struct {
	deps Dependencies
	// opened is closed once an open built the updater, initialized once the one
	// initialize of that updater ended.
	opened, initialized chan struct{}
	// failure is the error of initialize. It is written before initialized is
	// closed.
	failure error

	// mu guards the rest.
	mu      gate
	service *Service
	ports   rules.Ports
	// lost refuses every further open.
	lost bool
}

// NewLifetime builds the owner of the updater. It starts nothing.
func NewLifetime(deps Dependencies) *Lifetime {
	return &Lifetime{deps: deps, opened: make(chan struct{}), initialized: make(chan struct{}), mu: make(gate, 1)}
}

// Opened is the updater the commands are asked of, or ErrNotOpen.
func (l *Lifetime) Opened() (*Service, error) {
	l.mu.lock()
	defer l.mu.unlock()
	if l.service == nil {
		return nil, ErrNotOpen
	}
	return l.service, nil
}
