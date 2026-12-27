package updater

import (
	"context"
	"os"
	"sync"
	"sync/atomic"
	"time"

	"github.com/legrch/farol/apps/engine/modules/release/app/ports/capability"
	"github.com/legrch/farol/apps/engine/modules/release/app/ports/client"
	release "github.com/legrch/farol/apps/engine/modules/release/domain"
	updaterdomain "github.com/legrch/farol/apps/engine/modules/release/domain/updater"
	"github.com/legrch/farol/apps/engine/modules/release/infra/native/handoff"
	"github.com/legrch/farol/apps/engine/modules/release/infra/native/lock"
	"github.com/legrch/farol/apps/engine/modules/release/infra/native/probe"
	"github.com/legrch/farol/apps/engine/modules/release/infra/native/route"
	"github.com/legrch/farol/apps/engine/modules/release/infra/native/slot"
)

// closedAdmission is the closed custody proof (client.UpdaterAdmission).
type closedAdmission struct {
	transferred   *os.File
	mu            sync.Mutex
	slotOwner     *lock.Slot
	slotAttempted bool
	slotFailed    bool
	closed        bool
	files         route.Files
	until         time.Time
	inherited     *handoff.Verifier
	slot          *slot.Verifier
	update        *lock.Lease
	probeJoin     func() error // Original observer only; no replacement observation.
}

type process struct {
	probe *probe.Probe
	pid   int
	start string
	until time.Time
}

func (p process) Observe(ctx context.Context, pid int, start string) (handoff.ProcessState, error) {
	if p.probe == nil || pid != p.pid || start != p.start || p.probe.PID() != pid {
		return handoff.ProcessUnknown, fail(false)
	}
	observation, err := p.probe.Observe(ctx, p.until)
	return processResult(observation, err)
}

func processResult(observation client.ProcessObservation, err error) (handoff.ProcessState, error) {
	if err != nil {
		return handoff.ProcessUnknown, err
	}
	switch observation.Presence {
	case client.ProcessAbsent:
		if observation.Start == "" {
			return handoff.ProcessAbsent, nil
		}
	case client.ProcessPresent:
		// A reused PID remains present and refuses, irrespective of its birth token.
		if observation.Start != "" {
			return handoff.ProcessPresent, nil
		}
	}
	return handoff.ProcessUnknown, fail(true)
}

func newClosedAdmission(files route.Files, lease *os.File, r release.HelperRequest, expected []byte, until time.Time) (*closedAdmission, error) {
	probe, err := probe.New(int(r.PID))
	if err != nil {
		return nil, err
	}
	slot, err := slot.NewVerifier(files.Operation, slot.Identity(files.OperationIdentity), expected, until)
	if err != nil {
		return nil, err
	}
	p := r.Predecessor
	verifier, err := handoff.New(r.Home, files.Home, files.State, lease, handoff.Expected{
		StateIdentity: handoff.Identity(p.StateIdentity), LeaseIdentity: handoff.Identity(*r.LeaseIdentity), PID: int(r.PID), ProcessStart: r.ProcessStart, StartedAt: p.StartedAt, LastQuitSHA256: p.LastQuitSHA256,
	}, process{probe, int(r.PID), r.ProcessStart, until}, time.Now)
	if err != nil {
		return nil, err
	}
	return &closedAdmission{files: files, until: until, inherited: verifier, slot: slot, probeJoin: probe.Join}, nil
}

// takeSlot makes a single nonblocking attempt. The caller serializes access and
// keeps the lease through every effect and any outstanding observer return.
func takeSlot(ctx context.Context, files route.Files, until time.Time, attempted, failed *bool, owner **lock.Slot, reverify func(context.Context) error, transferred *os.File) error {
	if *failed {
		return fail(false)
	}
	if *owner != nil {
		if err := (*owner).Verify(ctx); err != nil {
			*failed = true
			return err
		}
		return nil
	}
	if *attempted {
		return fail(false)
	}
	*attempted = true
	if err := reverify(ctx); err != nil {
		return err
	}
	directory := lock.Directory{File: files.Applications, Identity: lock.Identity(files.ApplicationsIdentity)}
	var held *lock.Slot
	var err error
	if transferred != nil {
		held, err = lock.InheritSlot(ctx, directory, transferred, until)
	} else {
		held, err = lock.AcquireSlot(ctx, directory, until)
	}
	if err != nil {
		return err
	}
	*owner = held
	if err := reverify(ctx); err != nil {
		*failed = true
		return err
	}
	if err := held.Verify(ctx); err != nil {
		*failed = true
		return err
	}
	return nil
}

func (a *closedAdmission) Check(ctx context.Context) error {
	a.mu.Lock()
	defer a.mu.Unlock()
	if a.closed {
		return fail(false)
	}
	if err := takeSlot(ctx, a.files, a.until, &a.slotAttempted, &a.slotFailed, &a.slotOwner, a.files.Reverify, a.transferred); err != nil {
		return err
	}
	if err := a.files.Reverify(ctx); err != nil {
		return err
	}
	if err := a.inherited.VerifyClosed(ctx); err != nil {
		return err
	}
	if err := a.slot.Verify(ctx); err != nil {
		return err
	}
	if a.update != nil {
		return a.update.Verify(ctx)
	}
	return bound(ctx, a.until, time.Now)
}

func (a *closedAdmission) AcquireUpdate(ctx context.Context) error {
	a.mu.Lock()
	defer a.mu.Unlock()
	if a.closed {
		return fail(false)
	}
	if a.update != nil {
		return fail(false)
	}
	lease, err := lock.AcquireUpdate(ctx, lock.Directory{File: a.files.Update, Identity: lock.Identity(a.files.UpdateIdentity)}, a.until)
	a.update = lease
	return err
}

func (a *closedAdmission) Close() error {
	a.mu.Lock()
	defer a.mu.Unlock()
	if a.closed {
		return fail(false)
	}
	a.closed = true
	var closeUpdate func() error
	if a.update != nil {
		closeUpdate = a.update.Close
	}
	err := closeClosedOwners(a.probeJoin, closeUpdate)
	if a.slotOwner != nil {
		err = join(false, err, a.slotOwner.Close())
	}
	return err
}

// closeClosedOwners observes the original native return even after its
// bounded result failed. Only then may the scope release its update owner and
// borrowed route lifetime. A failed Join remains a cause and never becomes a
// successful observation.
func closeClosedOwners(joinProbe, closeUpdate func() error) error {
	var joined, closed error
	if joinProbe != nil {
		joined = joinProbe()
	}
	if closeUpdate != nil {
		closed = closeUpdate()
	}
	return join(false, joined, closed)
}

const (
	phaseNone int32 = iota
	phaseMarked
	phaseQuit
)

// predecessor is what the live admission asks of the running marker and Quit
// owner (*handoff.Live).
type predecessor interface {
	CaptureMarker(context.Context) error
	ConfirmIdentity(context.Context) error
	CheckMarker(context.Context) error
	WaitExit(context.Context, time.Time) error
	AwaitAbsent(context.Context, time.Time) error
	CheckUpdateStopped(context.Context) error
	ObserveUpdateQuit(context.Context) (string, error)
}

// liveAdmission is the live custody proof (client.UpdaterLiveAdmission).
type liveAdmission struct {
	mu                sync.Mutex
	slotOwner         *lock.Slot
	slotAttempted     bool
	slotFailed        bool
	closed            bool
	quitNote          string
	files             route.Files
	until             time.Time
	live              predecessor
	slot              *slot.Verifier
	update, promotion *lock.Lease
	probeJoin         func() error // Original observer only; no replacement observation.
	phase             atomic.Int32
}

func newLiveAdmission(files route.Files, r release.HelperRequest, expected []byte, until time.Time, waits capability.UpdaterWaits) (client.UpdaterLiveAdmission, error) {
	probe, err := probe.New(int(r.PID))
	if err != nil {
		return nil, err
	}
	slot, err := slot.NewVerifier(files.Operation, slot.Identity(files.OperationIdentity), expected, until)
	if err != nil {
		return nil, ctorFail(err, probe)
	}
	waiter, err := waits.New(r.ProcessStart, probe, Clock{})
	if err != nil {
		return nil, ctorFail(err, probe)
	}
	live, err := handoff.NewLive(r.Home, files.Home, files.State, handoff.Identity(files.StateIdentity), int(r.PID), r.ProcessStart, waiter, until)
	if err != nil {
		return nil, ctorFail(err, probe)
	}
	return &liveAdmission{files: files, until: until, live: live, slot: slot, probeJoin: probe.Join}, nil
}

// ctorFail joins the original observation after a failed constructor. A clean
// constructor error stays direct when that observation also ended cleanly, so
// its classification survives; any Join failure makes it unknown.
func ctorFail(err error, probe *probe.Probe) error {
	if joined := probe.Join(); joined != nil {
		return join(false, err, joined)
	}
	return err
}

// QuitNote is the diagnostic drain note Quit observed, if any.
func (a *liveAdmission) QuitNote() string {
	a.mu.Lock()
	defer a.mu.Unlock()
	return a.quitNote
}

func (a *liveAdmission) Check(ctx context.Context) error {
	a.mu.Lock()
	defer a.mu.Unlock()
	if a.closed {
		return fail(false)
	}
	if err := takeSlot(ctx, a.files, a.until, &a.slotAttempted, &a.slotFailed, &a.slotOwner, a.files.Reverify, nil); err != nil {
		return err
	}
	if err := a.files.Reverify(ctx); err != nil {
		return err
	}
	if err := a.slot.Verify(ctx); err != nil {
		return err
	}
	if a.update != nil {
		if err := a.update.Verify(ctx); err != nil {
			return err
		}
	}
	switch a.phase.Load() {
	case phaseMarked:
		if err := a.live.CheckMarker(ctx); err != nil {
			return err
		}
	case phaseQuit:
		if a.promotion == nil {
			return fail(true)
		}
		if err := a.promotion.Verify(ctx); err != nil {
			return err
		}
		// A successor can publish its marker before we acquire promotion. Only
		// the captured predecessor's leftover marker is diagnostic.
		if err := a.live.CheckUpdateStopped(ctx); err != nil {
			return err
		}
	}
	return bound(ctx, a.until, time.Now)
}

func (a *liveAdmission) AcquireUpdate(ctx context.Context) error {
	a.mu.Lock()
	defer a.mu.Unlock()
	if a.closed {
		return fail(false)
	}
	if a.update != nil {
		return fail(false)
	}
	lease, err := lock.AcquireUpdate(ctx, lock.Directory{File: a.files.Update, Identity: lock.Identity(a.files.UpdateIdentity)}, a.until)
	a.update = lease
	return err
}

func (a *liveAdmission) Capture(ctx context.Context) error {
	a.mu.Lock()
	defer a.mu.Unlock()
	if a.closed {
		return fail(false)
	}
	if a.phase.Load() != phaseNone {
		return fail(false)
	}
	if err := a.live.CaptureMarker(ctx); err != nil {
		return err
	}
	a.phase.Store(phaseMarked)
	return nil
}

func (a *liveAdmission) Confirm(ctx context.Context) error {
	a.mu.Lock()
	defer a.mu.Unlock()
	if a.closed {
		return fail(false)
	}
	if a.phase.Load() != phaseMarked {
		return fail(false)
	}
	return a.live.ConfirmIdentity(ctx)
}

func (a *liveAdmission) Wait(ctx context.Context, until time.Time) error {
	a.mu.Lock()
	defer a.mu.Unlock()
	if a.closed {
		return fail(false)
	}
	if a.phase.Load() != phaseMarked {
		return fail(false)
	}
	return a.live.WaitExit(ctx, until)
}

func (a *liveAdmission) Gone(ctx context.Context, until time.Time) error {
	a.mu.Lock()
	defer a.mu.Unlock()
	if a.closed {
		return fail(false)
	}
	if a.phase.Load() != phaseMarked {
		return fail(false)
	}
	return a.live.AwaitAbsent(ctx, until)
}

func (a *liveAdmission) Quit(ctx context.Context) error {
	a.mu.Lock()
	defer a.mu.Unlock()
	if a.closed {
		return fail(false)
	}
	if a.phase.Load() != phaseMarked || a.promotion != nil {
		return fail(false)
	}
	lease, err := a.takePromotion(ctx)
	a.promotion = lease
	if err != nil {
		return err
	}
	a.quitNote, err = a.live.ObserveUpdateQuit(ctx)
	if err != nil {
		return err
	}
	if a.quitNote != "" {
		write(a.files.Operation, "predecessor_exited", a.quitNote)
	}
	a.phase.Store(phaseQuit)
	return nil
}

const promotionPause = 250 * time.Millisecond

// takePromotion asks for the promotion lease again while the answer is "held",
// until PromotionWaitSeconds or the original bound. Every other answer is final.
// A launch that went on to run has published its own marker, which ends the
// wait: nothing is taken from a running app.
func (a *liveAdmission) takePromotion(ctx context.Context) (*lock.Lease, error) {
	state := lock.Directory{File: a.files.State, Identity: lock.Identity(a.files.StateIdentity)}
	stop := updaterdomain.WaitUntil(a.until, time.Now(), updaterdomain.PromotionWaitSeconds)
	for waiting := false; ; {
		lease, err := lock.AcquirePromotion(ctx, state, a.until)
		if !leaseHeld(err) || !time.Now().Add(promotionPause).Before(stop) {
			return lease, err
		}
		if !waiting {
			waiting = true
			write(a.files.Operation, "waiting_for_promotion", "owner_lease_held")
		}
		if ran := a.live.CheckUpdateStopped(ctx); ran != nil {
			return nil, ran
		}
		if ended := (Clock{}).Sleep(ctx, promotionPause); ended != nil {
			return nil, join(false, err, ended)
		}
	}
}

// leaseHeld is only the inspected "another holder" refusal of the lock owner.
func leaseHeld(err error) bool {
	failure, ok := err.(*lock.Failure)
	return ok && failure.Code == "owner_lease_held" && !failure.Internal && !failure.Uncertain
}

func (a *liveAdmission) Close() error {
	a.mu.Lock()
	defer a.mu.Unlock()
	if a.closed {
		return fail(false)
	}
	a.closed = true
	var closePromotion, closeUpdate func() error
	if a.promotion != nil {
		closePromotion = a.promotion.Close
	}
	if a.update != nil {
		closeUpdate = a.update.Close
	}
	err := closeLiveOwners(a.probeJoin, closePromotion, closeUpdate)
	if a.slotOwner != nil {
		err = join(false, err, a.slotOwner.Close())
	}
	return err
}

// closeLiveOwners joins the original observation before releasing either
// lease, then releases the promotion lease and the update lock. Every failure
// remains a cause; none becomes a successful release.
func closeLiveOwners(joinProbe, closePromotion, closeUpdate func() error) error {
	var joined, promoted, closed error
	if joinProbe != nil {
		joined = joinProbe()
	}
	if closePromotion != nil {
		promoted = closePromotion()
	}
	if closeUpdate != nil {
		closed = closeUpdate()
	}
	return join(false, joined, promoted, closed)
}
