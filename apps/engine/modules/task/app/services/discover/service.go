// Package discover finds the local Codex executables that may be offered to the
// owner, in a bounded set of places and within a bounded time. It runs no
// candidate: the probe of the chosen one stays the authority on whether it runs.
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

// Dependencies are a Service's ports. WithTimeout is the context function of
// that name, injected because this layer may not reach it.
type Dependencies struct {
	Places      codex.Places
	Files       client.Executables
	Signatures  client.Signatures
	WithTimeout func(context.Context, time.Duration) (context.Context, context.CancelFunc)
}

// Service holds no result: each call looks again. It remembers only the reads
// that still hang.
type Service struct {
	d  Dependencies
	mu gate
	// left are the reads a search stopped waiting for that still run.
	left map[*begun]bool
}

// New is inert.
func New(d Dependencies) *Service {
	return &Service{d: d, mu: make(gate, 1), left: map[*begun]bool{}}
}
