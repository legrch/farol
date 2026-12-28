package selftest

import (
	"context"

	"github.com/legrch/farol/apps/engine/modules/computer/app/ports/repo"
	"github.com/legrch/farol/apps/engine/modules/computer/app/ports/store"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/ledger"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/mutation"
)

// Run is the whole-run fence of one diagnostic run: an internal exclusion
// token, not authority to touch a workspace. The selected operations still
// acquire their ordinary authority. A run that admitted nothing can be
// abandoned; one that reached admission keeps its fence until its cleanup
// completes.
type Run struct {
	token                ledger.RunToken // its records keep its address
	state                *state
	service              *Service
	operation, workspace string
	ctx                  context.Context
	cancel               context.CancelFunc
	stop                 func() bool
	autoStop             func() bool
	released             chan struct{}
	// Guarded by L.
	active              bool
	callDone            chan struct{}
	cleanupStarted      bool                       // never retried
	fixtureWriteStarted bool                       // never retried
	fixtureEditStarted  bool                       // never retried
	fixtureWriteHash    string                     // set only from the durable original receipt
	fixtureFileIdentity mutation.DirectoryIdentity // the in-memory native publication witness
	fixtureFileHash     string                     // bound to that exact witness
	fixtureOperation    string                     // the exact durable connector operation
	fixtureCustody      store.ScratchFileCustody
	scratchCustody      store.ScratchDirectoryCustody
	scratchIdentity     mutation.DirectoryIdentity
}

// Owner is the token the run's records keep, nil for no run.
func (r *Run) Owner() *ledger.RunToken {
	if r == nil {
		return nil
	}
	return &r.token
}

// Operation is the run's own operation ID, its scratch creation's.
func (r *Run) Operation() string { return r.operation }

// Workspace is the workspace the run checks.
func (r *Run) Workspace() string { return r.workspace }

// Context is the run's lifetime; it ends with the run or the stage lifetime.
func (r *Run) Context() context.Context { return r.ctx }

// Released is closed once the run's fence is released.
func (r *Run) Released() <-chan struct{} { return r.released }

// BeginRunCommand opens the fence of one run over its own operation ID and
// workspace.
type BeginRunCommand struct {
	OperationID, Workspace string
}

// BeginRunResult is the admitted run.
type BeginRunResult struct{ Run *Run }

// BeginRun opens a run when staging is configured and live, nothing else of
// the self-test is held, the ledger admits and every record is eligible for
// staging beside. The run ends with ctx or the stage lifetime; it abandons
// itself then if it admitted nothing.
func (v *Service) BeginRun(ctx context.Context, cmd BeginRunCommand) (*BeginRunResult, error) {
	if ctx == nil || ctx.Err() != nil || !mutation.ScratchLeaf(mutation.ScratchPath(cmd.OperationID)) || !mutation.Identifier(cmd.Workspace, 120) {
		return nil, ErrUnavailable
	}
	s := v.s
	var run *Run
	v.ledger.With(func(h repo.LedgerHeld[*Attempt]) {
		if !s.staging() || !h.Entry(cmd.OperationID).Missing || s.run != nil || s.preflight != nil || s.stagePending || s.closed(h.State()) || ctx.Err() != nil {
			return
		}
		if !priorsEligible(h, "") {
			return
		}
		bounded, cancel := context.WithCancel(ctx)
		stop := v.after(s.lifetime, cancel)
		run = &Run{state: s, service: v, operation: cmd.OperationID, workspace: cmd.Workspace, ctx: bounded, cancel: cancel, stop: stop, released: make(chan struct{})}
		s.run = run
		run.autoStop = v.after(bounded, func() { _, _ = v.AbandonRun(context.Background(), AbandonRunCommand{Run: run}) })
	})
	if run == nil {
		return nil, ErrUnavailable
	}
	return &BeginRunResult{Run: run}, nil
}

// AbandonRunCommand abandons Run.
type AbandonRunCommand struct{ Run *Run }

// AbandonRunResult is empty: the run's fence is released.
type AbandonRunResult struct{}

// AbandonRun releases a run that admitted nothing. It never removes a fixture
// or settles a journal entry: a run that reached admission keeps its fence
// until an actual cleanup owner exists.
func (v *Service) AbandonRun(_ context.Context, cmd AbandonRunCommand) (*AbandonRunResult, error) {
	run := cmd.Run
	if run == nil || run.state != v.s {
		return nil, ErrUnavailable
	}
	abandoned := false
	v.ledger.With(func(h repo.LedgerHeld[*Attempt]) { abandoned = v.s.abandon(run, h.Entry) })
	if !abandoned {
		return nil, ErrUnavailable
	}
	return &AbandonRunResult{}, nil
}

// abandon releases run when it is current, outside every call, no stage is
// held and its own operation has no record. The caller holds L.
func (s *state) abandon(run *Run, entry func(string) ledger.Entry) bool {
	if s.run != run || run.active || s.stagePending || !entry(run.operation).Missing {
		return false
	}
	s.release(run)
	return true
}

// release ends the run's fence. The caller holds L.
func (s *state) release(run *Run) {
	s.run = nil
	close(run.released)
	run.stop()
	if run.autoStop != nil {
		run.autoStop()
	}
	run.cancel()
}

// Call is one call inside the run fence or the standalone preflight: its
// context ends with the caller's or the run's, and End leaves the fence.
// Every copy of a Call is the same call: they share one end.
type Call struct {
	ctx context.Context
	end func(completed bool)
}

// Context is the call's bounded context.
func (c *Call) Context() context.Context { return c.ctx }

// End leaves the call: it stops the bounding, then marks the run idle under
// L and closes the call's done channel. Only the first End of the call, from
// any copy, leaves it; a later one does nothing.
func (c *Call) End() { c.end(false) }

// enter marks run active for one call. The caller holds L and has checked
// every other condition.
func (r *Run) enter() chan struct{} {
	r.active, r.callDone = true, make(chan struct{})
	return r.callDone
}

// call bounds ctx by the run and ends the call under L with leave, which
// runs after the run is marked idle and its done channel closed, with the
// completion its end reported. The bounding stops before that critical
// section, or after it when settleFirst is set. The call ends once: the
// flag that says so is read and set under L and shared by every copy.
func (v *Service) call(ctx context.Context, run *Run, done chan struct{}, settleFirst bool, leave func(h repo.LedgerHeld[*Attempt], completed bool)) *Call {
	bounded, cancel := context.WithCancel(ctx)
	stop := v.after(run.ctx, cancel)
	ended := false // guarded by L
	settle := func(completed bool) {
		v.ledger.With(func(h repo.LedgerHeld[*Attempt]) {
			if ended {
				return
			}
			ended = true
			run.active = false
			close(done)
			if leave != nil {
				leave(h, completed)
			}
		})
	}
	return &Call{ctx: bounded, end: func(completed bool) {
		if settleFirst {
			settle(completed)
		}
		stop()
		cancel()
		if !settleFirst {
			settle(completed)
		}
	}}
}
