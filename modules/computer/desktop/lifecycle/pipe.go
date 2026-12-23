package lifecycle

import (
	"context"
	"strconv"
	"sync"
	"time"

	wire "github.com/legrch/farol/gen/desktop/v1"
	"github.com/legrch/farol/modules/computer/app/services/fence"
	app "github.com/legrch/farol/modules/computer/app/services/lifecycle"
	"github.com/legrch/farol/modules/computer/app/services/receipt"
	execution "github.com/legrch/farol/modules/computer/domain/fence"
	domain "github.com/legrch/farol/modules/computer/domain/lifecycle"
	"github.com/legrch/farol/transport/desktop"
)

// Custody is the owner of the launch root as the desktop asks it.
type Custody interface {
	Prepare(context.Context, app.PrepareCommand) (*app.PrepareResult, error)
	Stop(context.Context, app.StopCommand) (*app.StopResult, error)
	Wait(context.Context, app.WaitCommand) (*app.WaitResult, error)
	Confirm(context.Context, app.ConfirmCommand) (*app.ConfirmResult, error)
	Observe(context.Context, app.ObserveQuery) (*app.ObserveResult, error)
	Proof(context.Context, app.ProofQuery) (*app.ProofResult, error)
	Inherit(context.Context, app.InheritCommand) (*app.InheritResult, error)
	Fresh(context.Context, app.FreshCommand) (*app.FreshResult, error)
}

// Drains takes the fence alone for work that replaces the product.
type Drains interface {
	Drain(context.Context, fence.DrainCommand) (*fence.DrainResult, error)
}

// Receipts clears the connector verification receipt.
type Receipts interface {
	Clear(context.Context, receipt.ClearCommand) (*receipt.ClearResult, error)
	Confirm(context.Context, receipt.ConfirmCommand) (*receipt.ConfirmResult, error)
}

// Pipe is what the desktop asks of one launch root. It holds the one drain the
// desktop took until the desktop releases it or goes away.
type Pipe struct {
	lifetime Custody
	fence    Drains
	receipts Receipts

	mu     sync.Mutex
	held   *fence.Hold
	closed bool
}

func NewPipe(lifetime Custody, raised Drains, receipts Receipts) *Pipe {
	return &Pipe{lifetime: lifetime, fence: raised, receipts: receipts}
}

// Earlier is what the start knows of the run before it. Drained: the host saw
// it end, and start refuses where no recorded retirement proves that.
type Earlier struct{ Fresh, Drained bool }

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
	_, err := p.lifetime.Fresh(ctx, app.FreshCommand{Admit: start})
	return err
}

// Methods is the desktop's side of the launch root. A preparation, a wait and a
// confirmation hold for the members to leave, so they are served beside the
// other calls, and a Stop marks at once while one of them waits. Their order
// against the Stops is the revision a preparation and a confirmation carry,
// not the order in which they are served.
func (p *Pipe) Methods() map[string]desktop.Method {
	prepare := effect("ComputerLaunchPrepare", p.prepare)
	prepare.Concurrent = true
	wait := read("Empty", p.wait)
	wait.Concurrent = true
	confirm := effect("ComputerLaunchConfirm", p.confirm)
	confirm.Concurrent = true
	return map[string]desktop.Method{
		"computer.launch.prepare":  prepare,
		"computer.launch.stop":     effect("Empty", p.stop),
		"computer.launch.wait":     wait,
		"computer.launch.confirm":  confirm,
		"computer.launch.observe":  read("Empty", p.observe),
		"computer.launch.drain":    effect("Empty", p.drain),
		"computer.launch.release":  effect("Empty", p.release),
		"computer.receipt.clear":   effect("Empty", p.clear),
		"computer.receipt.confirm": effect("ComputerReceiptCleanup", p.cleanup),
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

// carried is the revision a call brings. A number that does not fit was never
// answered, and matches none.
func carried(lifetime, stop string) app.Revision {
	number, err := strconv.Atoi(stop)
	if err != nil {
		number = -1
	}
	return app.Revision{Lifetime: lifetime, Stop: number}
}

func (p *Pipe) prepare(ctx context.Context, body wire.ComputerLaunchPrepare) (*desktop.Outcome, error) {
	_, err := p.lifetime.Prepare(ctx, app.PrepareCommand{Digest: body.Digest, Seen: carried(body.LifecycleId, body.StopRevision)})
	return done(err)
}

func (p *Pipe) stop(ctx context.Context, _ wire.Empty) (*desktop.Outcome, error) {
	stopped, err := p.lifetime.Stop(ctx, app.StopCommand{})
	if err != nil {
		return answer(err)
	}
	return desktop.ShapedResult("ComputerLaunchRevision", wire.ComputerLaunchRevision{LifecycleId: stopped.Revision.Lifetime,
		StopRevision: strconv.Itoa(stopped.Revision.Stop)}, nil)
}

func (p *Pipe) wait(ctx context.Context, _ wire.Empty) (*desktop.Outcome, error) {
	_, err := p.lifetime.Wait(ctx, app.WaitCommand{})
	return done(err)
}

func (p *Pipe) confirm(ctx context.Context, body wire.ComputerLaunchConfirm) (*desktop.Outcome, error) {
	_, err := p.lifetime.Confirm(ctx, app.ConfirmCommand{Seen: carried(body.LifecycleId, body.StopRevision)})
	return done(err)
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
	shaped := wire.ComputerLaunchState{LifecycleId: proven.Revision.Lifetime, StopRevision: strconv.Itoa(proven.Revision.Stop),
		Stopping: now.Stopping, Unconfirmed: now.Unconfirmed, Interrupted: now.Interrupted}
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

func (p *Pipe) clear(ctx context.Context, _ wire.Empty) (*desktop.Outcome, error) {
	_, err := p.receipts.Clear(ctx, receipt.ClearCommand{})
	return done(err)
}

func (p *Pipe) cleanup(ctx context.Context, body wire.ComputerReceiptCleanup) (*desktop.Outcome, error) {
	cleared, err := p.receipts.Confirm(ctx, receipt.ConfirmCommand{ParentOperationID: body.ParentOperationId, EffectID: body.EffectId})
	if err != nil {
		return answer(err)
	}
	proof := cleared.Proof
	return desktop.ShapedResult("ComputerReceiptProof", wire.ComputerReceiptProof{ParentOperationId: proof.ParentOperationID,
		EffectId: proof.EffectID, Readback: proof.Readback, Digest: proof.Digest}, nil)
}
