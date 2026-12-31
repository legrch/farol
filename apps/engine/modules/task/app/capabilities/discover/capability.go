// Package discover finds the local Codex executables, in a bounded set of places
// and within a bounded time. A search runs no candidate. Only an offered one is
// ever run, by the probe, which stays the authority on whether it can be used.
package discover

import (
	"context"
	"time"

	"github.com/legrch/farol/apps/engine/kernel/domain/failure"
	"github.com/legrch/farol/apps/engine/modules/task/app/ports/client"
	"github.com/legrch/farol/apps/engine/modules/task/domain/codex"
)

const (
	// The desktop waits no longer than half a minute for one call.
	budget = 25 * time.Second
	// The time of one listing, of one look at a name and of one read of a file,
	// none out of what another left: what does not answer must not spend the
	// whole search, nor the time of what answers.
	candidateBudget = 10 * time.Second
	// What the desktop's evidence schema accepts, of candidates and of searched
	// names alike.
	maximumPlaces = 32
)

// ErrUnbounded says that there are more places than an answer may name, so
// nothing is offered.
var ErrUnbounded = failure.New(failure.Unavailable, "CODEX_HOST_DISCOVERY_FAILED")

// Dependencies are a Capability's ports. WithTimeout is the context function of
// that name, injected because this layer may not reach it.
type Dependencies struct {
	Places      codex.Places
	Files       client.Executables
	Signatures  client.Signatures
	Probe       client.CodexPick
	WithTimeout func(context.Context, time.Duration) (context.Context, context.CancelFunc)
}

// gate is a lock held by filling it.
type gate chan struct{}

func (g gate) lock() {
	g <- struct{}{}
}

func (g gate) unlock() {
	<-g
}

// measurement is one file as it was judged: its canonical path and its identity,
// which holds the digest of its bytes.
type measurement struct {
	path     string
	identity codex.Identity
}

// Capability keeps no search: each call looks again. It remembers the reads that
// still run and, for the engine's life, the proofs that qualified.
type Capability struct {
	d  Dependencies
	mu gate
	// reads are all that still run, true once their search stopped waiting.
	reads map[*begun]bool
	// closed begins no further read.
	closed    bool
	qualified map[measurement]codex.Probed
}

// New is inert.
func New(d Dependencies) *Capability {
	return &Capability{d: d, mu: make(gate, 1), reads: map[*begun]bool{}, qualified: map[measurement]codex.Probed{}}
}
