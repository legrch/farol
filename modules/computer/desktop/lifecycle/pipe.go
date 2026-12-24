package lifecycle

import (
	"context"
	"strconv"
	"sync"
	"time"

	wire "github.com/legrch/farol/gen/desktop/v1"
	"github.com/legrch/farol/modules/computer/app/services/fence"
	app "github.com/legrch/farol/modules/computer/app/services/lifecycle"
	execution "github.com/legrch/farol/modules/computer/domain/fence"
	domain "github.com/legrch/farol/modules/computer/domain/lifecycle"
	"github.com/legrch/farol/transport/desktop"
)

// Custody is the owner of the launch root as the desktop and, through Owner, a
// start and a drain ask it.
type Custody interface {
	Prepare(context.Context, app.PrepareCommand) (*app.PrepareResult, error)
	Stop(context.Context, app.StopCommand) (*app.StopResult, error)
	Wait(context.Context, app.WaitCommand) (*app.WaitResult, error)
	Confirm(context.Context, app.ConfirmCommand) (*app.ConfirmResult, error)
	Observe(context.Context, app.ObserveQuery) (*app.ObserveResult, error)
	MarkOwnerStop(context.Context, app.MarkOwnerStopCommand) (*app.MarkOwnerStopResult, error)
	ClearOwnerStop(context.Context, app.ClearOwnerStopCommand) (*app.ClearOwnerStopResult, error)
	OwnerStop(context.Context, app.OwnerStopQuery) (*app.OwnerStopResult, error)
	Proof(context.Context, app.ProofQuery) (*app.ProofResult, error)
	Inherit(context.Context, app.InheritCommand) (*app.InheritResult, error)
	Fresh(context.Context, app.FreshCommand) (*app.FreshResult, error)
}

// Fences takes the fence alone for work that replaces the product, and says
// whether a record stands in it.
type Fences interface {
	Drain(context.Context, fence.DrainCommand) (*fence.DrainResult, error)
	Standing(context.Context, fence.StandingQuery) (*fence.StandingResult, error)
}

// Pipe is what the desktop asks of one launch root. It holds the one drain the
// desktop took until the desktop releases it or goes away.
type Pipe struct {
	lifetime Custody
	fence    Fences

	mu     sync.Mutex
	held   *fence.Hold
	closed bool
}

func NewPipe(lifetime Custody, raised Fences) *Pipe {
	return &Pipe{lifetime: lifetime, fence: raised}
}

// Earlier is what the start knows of the run before it. Drained: the host saw
// it end, and start refuses where no recorded retirement proves that.
type Earlier struct {
	Fresh, Drained bool
	// Stop releases the original Stop an earlier run left unfinished, once a
	// fresh start has proven it over. Nil where the core holds none.
	Stop func(context.Context, bool) (bool, error)
}

// leaving is how long the start of a core waits for a member of a run that
// ended.
const leaving = time.Second

// Begin runs the core's own start over the launch root. A fresh one first goes
// past an inherited Stop, and keeps every member out from before start creates
// anything until it has returned. The successor of a drained run goes past its
// Stop once start has proven the drain; where the root says otherwise the Stop
// stays unconfirmed, which holds back no start of a core. Any other one just
// runs.
func (p *Pipe) Begin(ctx context.Context, earlier Earlier, start func(context.Context) error) error {
	if p == nil || !earlier.Fresh {
		err := start(ctx)
		if err == nil && p != nil && earlier.Drained {
			_, _ = p.lifetime.Inherit(ctx, app.InheritCommand{Patience: leaving})
		}
		return err
	}
	_, err := p.lifetime.Fresh(ctx, app.FreshCommand{Admit: start, Inherited: earlier.Stop})
	return err
}

// Methods is the desktop's side of the launch root. The launch is prepared,
// stopped and confirmed inside this process alone, through Owner.
func (p *Pipe) Methods() map[string]desktop.Method {
	return map[string]desktop.Method{
		"computer.launch.observe": read("Empty", p.observe),
		"computer.launch.drain":   effect("Empty", p.drain),
		"computer.launch.release": effect("Empty", p.release),
	}
}

type handled[T any] func(context.Context, T) (*desktop.Outcome, error)

func effect[T any](shape string, handle handled[T]) desktop.Method {
	return desktop.Method{Handle: func(ctx context.Context, r desktop.Request) (*desktop.Outcome, error) {
		var body T
		if r.OperationID == "" || desktop.DecodeBody(r, shape, &body) != nil {
			return desktop.InvalidRequest()
		}
		return handle(ctx, body)
	}}
}

func read[T any](shape string, handle handled[T]) desktop.Method {
	return desktop.Method{Handle: func(ctx context.Context, r desktop.Request) (*desktop.Outcome, error) {
		var body T
		if !desktop.DecodeRead(r, shape, &body) {
			return desktop.InvalidRequest()
		}
		return handle(ctx, body)
	}}
}

// done answers a call that only changed something.
func done(err error) (*desktop.Outcome, error) {
	if err != nil {
		return answer(err)
	}
	return desktop.ShapedResult("Empty", wire.Empty{}, nil)
}

func (p *Pipe) observe(ctx context.Context, _ wire.Empty) (*desktop.Outcome, error) {
	now, err := p.lifetime.Observe(ctx, app.ObserveQuery{})
	if err != nil {
		return answer(err)
	}
	proven, err := p.lifetime.Proof(ctx, app.ProofQuery{})
	if err != nil {
		return answer(err)
	}
	// A fence that cannot be listed counts as holding a record.
	standing, err := p.fence.Standing(ctx, fence.StandingQuery{})
	shaped := wire.ComputerLaunchState{LifecycleId: proven.Revision.Lifetime, StopRevision: strconv.Itoa(proven.Revision.Stop),
		Stopping: now.Stopping, Unconfirmed: now.Unconfirmed, Interrupted: now.Interrupted,
		Fenced: err != nil || standing.Recorded}
	if proof := proven.Proof; proof != nil {
		shaped.Proof = &wire.ComputerLaunchProof{LifecycleId: proof.Lifetime,
			StopRevision: strconv.Itoa(proof.Stop), PreparationRevision: strconv.Itoa(proof.Preparation)}
	}
	return desktop.ShapedResult("ComputerLaunchState", shaped, nil)
}

// drain takes the fence alone and keeps it. It waits for nobody.
func (p *Pipe) drain(ctx context.Context, _ wire.Empty) (*desktop.Outcome, error) {
	p.mu.Lock()
	defer p.mu.Unlock()
	switch {
	case p.closed:
		return answer(domain.ErrAbsent)
	case p.held != nil:
		return answer(execution.ErrBusy)
	}
	taken, err := p.fence.Drain(ctx, fence.DrainCommand{})
	if err != nil {
		return answer(err)
	}
	p.held = taken.Lock
	return done(nil)
}

// release gives the drain up. Without one there is nothing to give up.
func (p *Pipe) release(context.Context, wire.Empty) (*desktop.Outcome, error) {
	if err := p.give(); err != nil {
		return answer(execution.ErrRelease)
	}
	return done(nil)
}

func (p *Pipe) give() error {
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.held == nil {
		return nil
	}
	held := p.held
	p.held = nil
	return held.Release()
}

// Close is the desktop gone: what it held is given up, and it takes no more.
func (p *Pipe) Close() error {
	p.mu.Lock()
	p.closed = true
	p.mu.Unlock()
	return p.give()
}
