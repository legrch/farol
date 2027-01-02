package handofffixture

import (
	"context"
	"sync/atomic"
	"time"

	capabilityport "github.com/legrch/farol/apps/engine/modules/task/app/ports/capability"
	"github.com/legrch/farol/apps/engine/modules/task/domain"
	"github.com/legrch/farol/apps/engine/modules/task/domain/task"
)

// Run is a scripted run of the handoff, for the tests of its services. It takes
// calls until it is ended and hears one opening.
type Run struct {
	Parts   *capabilityport.HandoffParts
	Opening error
	// Opens counts the lifetimes it opened, at most one, and Asked the calls that
	// asked for one.
	Opens int
	Asked int
	Ended atomic.Bool
}

func (r *Run) Enter(bool) (func(), error) {
	if r.Ended.Load() {
		return nil, domain.ErrUnavailable
	}
	return func() {}, nil
}

func (r *Run) Open() (*capabilityport.HandoffParts, error) {
	r.Opens, r.Asked = 1, r.Asked+1
	if r.Opening != nil {
		return nil, r.Opening
	}
	return r.Parts, nil
}

func (r *Run) Ending() bool { return r.Ended.Load() }

// Ports are those of this run over the given saved route, with a look of its
// own and a change told of every launch.
func (e *Engine) Ports(route capabilityport.HandoffGrants, launched func()) capabilityport.HandoffParts {
	e.T.Helper()
	looks := e.Observing(route)
	return capabilityport.HandoffParts{
		Origin:      e.origin,
		Journal:     e.Records,
		Lifetime:    e.Served,
		Access:      e.Access,
		Observation: looks,
		Projects:    e.Agency,
		Effects:     e.Changing(looks, launched),
	}
}

// Fixed is a publication without a mutable read counter. The provider and the
// filesystem journal are the same ones the foreground calls see.
type Fixed struct {
	Grant capabilityport.HandoffGrant
}

func (g Fixed) Current(context.Context) (*capabilityport.HandoffGrant, error) { return &g.Grant, nil }

// Compressed is context.WithDeadline for a reader over the engine's still clock:
// the pause between two of its observations takes a millisecond.
func (e *Engine) Compressed(pause time.Duration) func(context.Context, time.Time) (context.Context, context.CancelFunc) {
	return func(ctx context.Context, end time.Time) (context.Context, context.CancelFunc) {
		if end.Equal(e.Now().Add(pause)) {
			return context.WithTimeout(ctx, time.Millisecond)
		}
		if end.Before(time.Now()) {
			return context.WithTimeout(ctx, end.Sub(e.Now()))
		}
		return context.WithDeadline(ctx, end)
	}
}

// Retire ends the lifetime of this run and joins the calls over it.
func (e *Engine) Retire(ctx context.Context, join func(context.Context) bool) error {
	err := e.Lifetime.Close(ctx)
	if !join(ctx) {
		return domain.ErrUnknown
	}
	return err
}

// Answered waits for the journal to have the answer of the operation "op". It
// reads only the journal: Status or Result would themselves collect.
func (e *Engine) Answered(answer string) {
	e.T.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	for {
		op, err := e.Store.FindOperation(ctx, "op")
		if err != nil {
			e.T.Fatal(err)
		}
		if op != nil && op.Settled && op.Receipt.Lifecycle == task.Completed {
			if op.Receipt.Result != answer || e.Codex.Sent() != 1 {
				e.T.Fatal(op.Receipt, e.Codex.Sent())
			}
			return
		}
		time.Sleep(time.Millisecond)
	}
}
