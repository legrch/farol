package updater

import (
	"context"
	"github.com/legrch/farol/apps/engine/modules/release/app/ports/capability"
	"github.com/legrch/farol/apps/engine/modules/release/app/ports/client"
	updaterdomain "github.com/legrch/farol/apps/engine/modules/release/domain/updater"
	"time"
)

// The pre-ACK refusal contract mirrors resources/native/update_helper.py main():
// a Refusal raised after the request was parsed and before any handoff frame
// was sent emits ONE `refused` handoff frame carrying the code, then reports
// {"phase": P, "error": C, "operationId": ID} and exits 70.
//
// A refusal reaches that path only when it is provably clean: a DIRECT, non-nil
// classified error whose own flags say neither Internal nor Uncertain (see
// refusalOf). Wrapped, joined, opaque, internal or uncertain errors, a refusal
// after the first frame, and any failure of the refused frame itself keep the
// unknown outcome (79) and send no further frame. The single actual attempt is
// never retried.

// refusalRecord carries a clean refusal out of a scope whose wrappers would
// otherwise erase its classification (ready). It is recorded at the refusal
// site, inside a scope that then settles normally, and is only a request to
// refuse: it has not emitted anything.
type refusalRecord struct{ phase, code string }

func (*refusalRecord) Error() string { return "release_closed_helper_clean_refusal" }

// UpdaterUnknown: a refusal is only meaningful standing alone. Beside any other
// cause it is part of an unknown outcome.
func (*refusalRecord) UpdaterUnknown() bool { return true }

// refused is the outer outcome after exactly one refused frame was written.
// Only refusalPath.refuse constructs it, and only terminal maps it to a
// refusal. It is not wrapped by custody cleanup unless a cleanup step fails,
// which makes the outcome unknown.
type refused struct{ operationID, phase, code string }

func (*refused) Error() string { return "release_closed_helper_refused" }

// UpdaterUnknown: beside any other cause a sent refusal is unknown.
func (*refused) UpdaterUnknown() bool { return true }

// refusalOf classifies a DIRECT error only. It never unwraps: each application
// or custody owner already derives Internal/Uncertain from its own causes, so
// those flags are authoritative and no second cause rule applies. Typed-nil,
// wrapped, joined and foreign errors are not refusals. Codes that a type
// canonicalizes in Error() must equal that canonical text.
func refusalOf(err error) (phase, code string, ok bool) {
	switch f := err.(type) {
	case *refusalRecord:
		if f != nil {
			phase, code, ok = f.phase, f.code, true
		}
	case updaterdomain.ClassifiedRefusal:
		phase, code, ok = f.UpdaterRefusal()
	}
	if !ok || !updaterdomain.Phase(phase) || !updaterdomain.Code(code) {
		return "", "", false
	}
	return phase, code, true
}

// refusalPath is the one pre-ACK refusal outcome shared by the closed and live
// compositions. It holds only the parsed request's protocol owner, the
// effective context bound to the original absolute limit, and the composition's
// single ACK channel.
type refusalPath struct {
	ctx         context.Context
	until       time.Time
	clock       client.UpdaterClock
	protocol    capability.UpdaterProtocol
	operationID string
	emit        func(context.Context, time.Time, []byte) error
	exposed     *bool
	// sent is the refusal whose frame was written inside the borrowed route
	// scope (see settle). It is read only after that scope returned.
	sent *refused
	// entered is set when the route scope actually invoked the callback.
	entered bool
}

// refuse turns a pre-ACK failure into its outcome. A provably clean refusal
// emits exactly one refused frame and returns *refused; everything else
// returns the same unknown failure the composition returned before. It is
// never called after a frame was sent.
func (p *refusalPath) refuse(err error) error {
	phase, code, ok := refusalOf(err)
	if !ok || *p.exposed {
		return fail(*p.exposed, err)
	}
	// The original absolute bound still governs: a late refusal sends nothing.
	if late := bound(p.clock, p.ctx, p.until); late != nil {
		return fail(false, err, late)
	}
	frame, buildErr := p.protocol.BuildHandoff(p.ctx, updaterdomain.RefusedPhase, &code)
	if buildErr != nil || len(frame) == 0 {
		return fail(buildErr == nil, err, buildErr)
	}
	// The one actual attempt. A failed write may still have exposed bytes, so
	// it is unknown; there is no second frame, retry or receipt.
	*p.exposed = true
	if emitErr := p.emit(p.ctx, p.until, frame); emitErr != nil {
		return fail(true, err, emitErr)
	}
	return &refused{operationID: p.operationID, phase: phase, code: code}
}

// settle runs the pre-ACK/post-ACK body inside the borrowed route scope. The
// native route scope re-wraps every callback error as an opaque failure, which
// would erase a sent refusal, so the refusal is recorded here and the scope
// settles normally: its own post-callback custody verification still runs, and
// any failure of it, of the cleanup or of the bound makes the outcome unknown
// (finish). It never converts anything else.
func (p *refusalPath) settle(fn func(client.UpdaterFiles) error) func(client.UpdaterFiles) error {
	return func(files client.UpdaterFiles) error {
		p.entered = true
		err := fn(files)
		if r, ok := err.(*refused); ok && r != nil {
			p.sent = r
			return nil
		}
		return err
	}
}

// finish reports the outcome of the whole scope. A recorded refusal is the
// result only when every scope around it also returned cleanly.
func (p *refusalPath) finish(outer error) error {
	if p.sent == nil {
		return outer
	}
	if outer != nil {
		return fail(true, outer, p.sent)
	}
	return p.sent
}

// beforeCallback judges an error that WithFiles returned WITHOUT entering the
// callback (its own pre-borrow verification, for example a pinned directory
// replaced since Open). Such an error is a direct classification, not a
// callback cause, so it takes the same refusal path, but only after the routes
// closed successfully: a cleanup failure, a wrapped, joined, internal or
// uncertain error, an elapsed bound or an already-sent frame stay unknown. The
// caller's deferred cleanup must not close the routes a second time.
func (p *refusalPath) beforeCallback(err error, closeRoutes func() error) error {
	if err == nil || p.entered {
		return err
	}
	if closeErr := closeRoutes(); closeErr != nil {
		return fail(*p.exposed, err, closeErr)
	}
	return p.refuse(err)
}
