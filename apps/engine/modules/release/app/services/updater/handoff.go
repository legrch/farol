package updater

import (
	"context"

	"github.com/legrch/farol/apps/engine/modules/release/app/ports/capability"
	"github.com/legrch/farol/apps/engine/modules/release/app/ports/client"
	release "github.com/legrch/farol/apps/engine/modules/release/domain"
	updaterdomain "github.com/legrch/farol/apps/engine/modules/release/domain/updater"
)

// Sender is the parent of an explicitly requested closed update. A successful
// exchange authorizes waiting for this child only. It cannot certify installation.
type Sender struct {
	Protocols capability.ClosedProtocols
	Checks    capability.ClosedChecks
	Exchange  client.OwnedExchange
}

// SendCommand carries the exact durable dispatch digest and serialized request.
type SendCommand struct {
	Session *updaterdomain.ClosedCommand
	Input   []byte
	Record  string
}

type SendResult struct {
	Record  string
	Helper  release.HelperSelfIdentity
	pending *transfer
}

// The public result fields are observations, never input to a second attempt.
// Copies share the same completion, serialized by the command owner.
type transfer struct {
	session  *updaterdomain.ClosedCommand
	protocol capability.ClosedProtocol
	op       release.Operation
	closure  updaterdomain.Closure
	helper   release.HelperSelfIdentity
	record   string
}

// refusedTransfer is a handoff that the helper answered with a refusal. Its own
// exit still has to prove that it changed nothing.
type refusedTransfer struct {
	transfer
	code string
}

func (r *refusedTransfer) proven(ctx context.Context, process client.ClosedProcess) bool {
	exit, err := process.WaitClosed(ctx, r.helper)
	if err != nil || exit.Helper != r.helper || exit.Signal != "" || len(exit.Output) > 4096 {
		return false
	}
	terminal, err := r.protocol.Refusal(ctx, r.code, append([]byte(nil), exit.Output...))
	if err != nil {
		return false
	}
	pid := int(r.helper.PID)
	return r.session.HelperRefused(updaterdomain.Launch{
		OperationID: r.op.ID, Status: "refused", Reason: r.code, PID: &pid, Closed: true, Correlated: true, Phase: updaterdomain.RefusedPhase,
		Exit: &updaterdomain.LaunchExit{Code: exit.Code, Terminal: &terminal},
	})
}

func recordDigest(d string) bool {
	if len(d) != 64 {
		return false
	}
	for _, b := range d {
		if !(b >= '0' && b <= '9' || b >= 'a' && b <= 'f') {
			return false
		}
	}
	return true
}

// Send consumes the original closure before the first call out. The only two
// writes before request exposure form a digest chain starting at dispatch.
func (s Sender) Send(ctx context.Context, cmd SendCommand) (*SendResult, error) {
	result, _, err := s.send(ctx, cmd)
	return result, err
}

func (s Sender) send(ctx context.Context, cmd SendCommand) (result *SendResult, refused *refusedTransfer, err error) {
	session := cmd.Session
	closure, ok := session.BeginHandoff()
	if !ok {
		return nil, nil, fail(false)
	}
	defer func() {
		if p := recover(); p != nil {
			result, err = nil, fail(true, panicOf(p))
		}
		if !session.EndHandoff(err == nil && result != nil) && err == nil {
			result, err = nil, fail(true)
		}
	}()
	if ctx == nil || ctx.Err() != nil || s.Protocols == nil || s.Checks == nil || s.Exchange == nil || !recordDigest(cmd.Record) || len(cmd.Input) == 0 || len(cmd.Input) > 8192 {
		return nil, nil, fail(false)
	}
	input := append([]byte(nil), cmd.Input...)
	protocol, err := s.Protocols.BindClosed(ctx, append([]byte(nil), input...))
	if err != nil || protocol == nil {
		return nil, nil, fail(false, err)
	}
	r, err := protocol.Request(ctx)
	if err != nil || !closedValid(r) || r.RelaunchPresentation != nil || *r.Predecessor != closure.Receipt ||
		r.PID != closure.Desktop.PID || r.ProcessStart != closure.Desktop.ProcessStart || r.PID <= 1 || r.ProcessStart == "" ||
		r.StagedIdentity.Device == "" || r.StagedIdentity.Inode == "" || r.StagedBirth == "" {
		return nil, nil, fail(false, err)
	}
	op := release.Operation{ID: r.OperationID, Source: release.Build(r.Source), Target: release.Build(r.Target)}
	lease := *r.LeaseIdentity
	record := cmd.Record
	var helper release.HelperSelfIdentity
	inspect := func(active context.Context, ack bool) error {
		if active.Err() != nil || ctx.Err() != nil {
			return fail(false, active.Err(), ctx.Err())
		}
		// Request returns an independent snapshot on every call, so the observer
		// cannot mutate the request that authorizes the next transition.
		snapshot, e := protocol.Request(active)
		if e != nil {
			return e
		}
		current, e := s.Checks.Inspect(active, snapshot, record, helper, ack)
		if e != nil || current != closure || active.Err() != nil || ctx.Err() != nil {
			return fail(false, e, active.Err(), ctx.Err())
		}
		return nil
	}
	inspected, ready := false, false
	preflight := func(active context.Context) error {
		if inspected {
			return fail(false)
		}
		inspected = true
		if e := inspect(active, false); e != nil {
			return e
		}
		ready = true
		return nil
	}
	attempted, admitted, confirmed := false, false, false
	before := func(active context.Context, child release.HelperSelfIdentity) error {
		if !ready || attempted || child.PID <= 1 || child.ProcessStart == "" {
			return fail(true)
		}
		attempted = true
		helper = child
		for _, stage := range []release.HelperSelfIdentity{{PID: child.PID}, child} {
			if active.Err() != nil || ctx.Err() != nil {
				return fail(true)
			}
			next, e := s.Checks.Record(active, op, record, stage)
			if e != nil || !recordDigest(next) || next == record || next == cmd.Record {
				return fail(true, e)
			}
			record = next
		}
		if e := inspect(active, false); e != nil {
			return fail(true, e)
		}
		if !session.AllowSend(op, helper, closure) {
			return fail(true)
		}
		admitted = true
		return nil
	}
	confirm := func(active context.Context, child release.HelperSelfIdentity, ack []byte) ([]byte, error) {
		if !admitted || confirmed || helper != child || active.Err() != nil || ctx.Err() != nil {
			return nil, fail(true)
		}
		admitted = false
		frame, e := protocol.ConfirmClosed(active, ack)
		if e != nil || len(frame) == 0 || len(frame) > 4096 {
			if code, answered := protocol.Refused(active, ack); answered == nil {
				refused = &refusedTransfer{transfer: transfer{session: session, protocol: protocol, op: op, closure: closure, helper: helper, record: record}, code: code}
			}
			return nil, fail(true, e)
		}
		if e = inspect(active, true); e != nil {
			return nil, fail(true, e)
		}
		confirmed = true
		return frame, nil
	}
	if err = s.Exchange.Exchange(ctx, input, lease, op.Target, preflight, before, confirm); err != nil || !confirmed || ctx.Err() != nil {
		return nil, refused, fail(ready || attempted, err, ctx.Err())
	}
	return &SendResult{Helper: helper, Record: record, pending: &transfer{
		session: session, protocol: protocol, op: op, closure: closure, helper: helper, record: record,
	}}, nil, nil
}

// Finish consumes the only outstanding observation before calling the waiter.
// A successful continuation is already a possible effect, so all failures,
// including loss of the terminal response, remain unknown.
func (r *SendResult) Finish(ctx context.Context, process client.ClosedProcess, target capability.ClosedTarget) (err error) {
	if r == nil || r.pending == nil || r.pending.session == nil {
		return fail(true)
	}
	p := r.pending
	session := p.session
	p.session = nil
	var proof updaterdomain.ClosedResult
	defer func() {
		if v := recover(); v != nil {
			err = fail(true, panicOf(v))
		}
		if err != nil {
			proof = updaterdomain.ClosedResult{}
		}
		if !session.Verified(proof) && err == nil {
			err = fail(true)
		}
	}()
	if ctx == nil || ctx.Err() != nil || process == nil || target == nil || r.Helper != p.helper || r.Record != p.record {
		return fail(true)
	}
	exit, err := process.WaitClosed(ctx, p.helper)
	if err != nil || ctx.Err() != nil || exit.Helper != p.helper || exit.Code == nil || *exit.Code != 0 || exit.Signal != "" || len(exit.Output) == 0 || len(exit.Output) > 4096 {
		return fail(true, err, ctx.Err())
	}
	code := *exit.Code
	terminal, err := p.protocol.Terminal(ctx, append([]byte(nil), exit.Output...))
	if err != nil || ctx.Err() != nil {
		return fail(true, err, ctx.Err())
	}
	pid := int(p.helper.PID)
	launch := updaterdomain.Launch{
		OperationID: p.op.ID, Status: "terminal", PID: &pid, Closed: true, Correlated: true, Phase: updaterdomain.ClosedPredecessorReady, Released: true, Continued: true,
		Exit: &updaterdomain.LaunchExit{Code: &code, Terminal: &terminal},
	}
	if launch.Decide() != updaterdomain.Applied {
		return fail(true)
	}
	after, err := target.Installed(ctx, p.op, p.record, p.helper)
	if err != nil || ctx.Err() != nil {
		return fail(true, err, ctx.Err())
	}
	proof = updaterdomain.ClosedResult{Operation: p.op, Original: p.helper, Exited: exit.Helper, Launch: launch, Installed: p.op.Target, Before: p.closure, After: after}
	return nil
}

// Transfer owns a complete closed update exchange and its verification.
type Transfer struct {
	Protocols capability.ClosedProtocols
	Exchange  client.OwnedExchange
	Process   client.ClosedProcess
}

// Complete consumes the admission even when a required dependency is absent.
// A helper identity is returned only after its exit and installation are verified.
func (t Transfer) Complete(ctx context.Context, session *updaterdomain.ClosedCommand, input []byte, record string, observer capability.ClosedObserver) (release.HelperSelfIdentity, error) {
	if t.Process == nil {
		if _, ok := session.BeginHandoff(); ok {
			session.EndHandoff(false)
		}
		return release.HelperSelfIdentity{}, fail(false)
	}
	result, refused, err := (Sender{Protocols: t.Protocols, Checks: observer, Exchange: t.Exchange}).send(ctx, SendCommand{Session: session, Input: input, Record: record})
	if err != nil {
		if refused != nil {
			// The session keeps the proof for the caller, who has only this error.
			refused.proven(ctx, t.Process)
		}
		return release.HelperSelfIdentity{}, err
	}
	if err := result.Finish(ctx, t.Process, observer); err != nil {
		return release.HelperSelfIdentity{}, err
	}
	return result.Helper, nil
}

var _ capability.ClosedTransfer = Transfer{}
