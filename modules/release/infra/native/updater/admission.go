package updater

import (
	"context"
	"os"
	"sync/atomic"
	"time"

	"github.com/legrch/farol/modules/release/app/port"
	"github.com/legrch/farol/modules/release/infra/native/handoff"
	"github.com/legrch/farol/modules/release/infra/native/helperlocks"
	"github.com/legrch/farol/modules/release/infra/native/helperroutes"
	"github.com/legrch/farol/modules/release/infra/native/processprobe"
	"github.com/legrch/farol/modules/release/infra/native/slotbinding"
)

// closedAdmission is the closed custody proof (port.UpdaterAdmission).
type closedAdmission struct {
	files     helperroutes.Files
	until     time.Time
	inherited *handoff.Verifier
	slot      *slotbinding.Verifier
	update    *helperlocks.Lease
	probeJoin func() error // Original observer only; no replacement observation.
}

type process struct {
	probe *processprobe.Probe
	pid   int
	start string
	until time.Time
}

func (p process) Observe(ctx context.Context, pid int, start string) (handoff.ProcessState, error) {
	if p.probe == nil || pid != p.pid || start != p.start || p.probe.PID() != pid {
		return handoff.ProcessUnknown, port.UpdaterFail(false)
	}
	observation, err := p.probe.Observe(ctx, p.until)
	return processResult(observation, err)
}

func processResult(observation port.ProcessObservation, err error) (handoff.ProcessState, error) {
	if err != nil {
		return handoff.ProcessUnknown, err
	}
	switch observation.Presence {
	case port.ProcessAbsent:
		if observation.Start == "" {
			return handoff.ProcessAbsent, nil
		}
	case port.ProcessPresent:
		// A reused PID remains present and refuses, irrespective of its birth token.
		if observation.Start != "" {
			return handoff.ProcessPresent, nil
		}
	}
	return handoff.ProcessUnknown, port.UpdaterFail(true)
}

func newClosedAdmission(files helperroutes.Files, lease *os.File, r port.HelperRequest, expected []byte, until time.Time) (port.UpdaterAdmission, error) {
	probe, err := processprobe.New(int(r.PID))
	if err != nil {
		return nil, err
	}
	slot, err := slotbinding.NewVerifier(files.Operation, slotbinding.Identity(files.OperationIdentity), expected, until)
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

func (a *closedAdmission) Check(ctx context.Context) error {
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
	return port.UpdaterBound(ctx, a.until, time.Now)
}

func (a *closedAdmission) AcquireUpdate(ctx context.Context) error {
	if a.update != nil {
		return port.UpdaterFail(false)
	}
	lease, err := helperlocks.AcquireUpdate(ctx, helperlocks.Directory{File: a.files.Update, Identity: helperlocks.Identity(a.files.UpdateIdentity)}, a.until)
	a.update = lease
	return err
}

func (a *closedAdmission) Close() error {
	var closeUpdate func() error
	if a.update != nil {
		closeUpdate = a.update.Close
	}
	return closeClosedOwners(a.probeJoin, closeUpdate)
}

// closeClosedOwners observes the original native return even after its
// bounded result failed. Only then may the scope release its update owner and
// borrowed route lifetime. A failed Join remains a cause and never becomes a
// successful observation.
func closeClosedOwners(join, closeUpdate func() error) error {
	var joined, closed error
	if join != nil {
		joined = join()
	}
	if closeUpdate != nil {
		closed = closeUpdate()
	}
	return port.UpdaterJoin(false, joined, closed)
}

const (
	phaseNone int32 = iota
	phaseMarked
	phaseQuit
)

// liveAdmission is the live custody proof (port.UpdaterLiveAdmission).
type liveAdmission struct {
	quitNote          string
	files             helperroutes.Files
	until             time.Time
	live              *handoff.Live
	slot              *slotbinding.Verifier
	update, promotion *helperlocks.Lease
	probeJoin         func() error // Original observer only; no replacement observation.
	phase             atomic.Int32
}

func newLiveAdmission(files helperroutes.Files, r port.HelperRequest, expected []byte, until time.Time, waits port.UpdaterWaits) (port.UpdaterLiveAdmission, error) {
	probe, err := processprobe.New(int(r.PID))
	if err != nil {
		return nil, err
	}
	slot, err := slotbinding.NewVerifier(files.Operation, slotbinding.Identity(files.OperationIdentity), expected, until)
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
func ctorFail(err error, probe *processprobe.Probe) error {
	if joined := probe.Join(); joined != nil {
		return port.UpdaterJoin(false, err, joined)
	}
	return err
}

// QuitNote is the diagnostic drain note Quit observed, if any.
func (a *liveAdmission) QuitNote() string { return a.quitNote }

func (a *liveAdmission) Check(ctx context.Context) error {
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
			return port.UpdaterFail(true)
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
	return port.UpdaterBound(ctx, a.until, time.Now)
}

func (a *liveAdmission) AcquireUpdate(ctx context.Context) error {
	if a.update != nil {
		return port.UpdaterFail(false)
	}
	lease, err := helperlocks.AcquireUpdate(ctx, helperlocks.Directory{File: a.files.Update, Identity: helperlocks.Identity(a.files.UpdateIdentity)}, a.until)
	a.update = lease
	return err
}

func (a *liveAdmission) Capture(ctx context.Context) error {
	if a.phase.Load() != phaseNone {
		return port.UpdaterFail(false)
	}
	if err := a.live.CaptureMarker(ctx); err != nil {
		return err
	}
	a.phase.Store(phaseMarked)
	return nil
}

func (a *liveAdmission) Confirm(ctx context.Context) error {
	if a.phase.Load() != phaseMarked {
		return port.UpdaterFail(false)
	}
	return a.live.ConfirmIdentity(ctx)
}

func (a *liveAdmission) Wait(ctx context.Context, until time.Time) error {
	if a.phase.Load() != phaseMarked {
		return port.UpdaterFail(false)
	}
	return a.live.WaitExit(ctx, until)
}

func (a *liveAdmission) Quit(ctx context.Context) error {
	if a.phase.Load() != phaseMarked || a.promotion != nil {
		return port.UpdaterFail(false)
	}
	lease, err := helperlocks.AcquirePromotion(ctx, helperlocks.Directory{File: a.files.State, Identity: helperlocks.Identity(a.files.StateIdentity)}, a.until)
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

func (a *liveAdmission) Close() error {
	var closePromotion, closeUpdate func() error
	if a.promotion != nil {
		closePromotion = a.promotion.Close
	}
	if a.update != nil {
		closeUpdate = a.update.Close
	}
	return closeLiveOwners(a.probeJoin, closePromotion, closeUpdate)
}

// closeLiveOwners joins the original observation before releasing either
// lease, then releases the promotion lease and the update lock. Every failure
// remains a cause; none becomes a successful release.
func closeLiveOwners(join, closePromotion, closeUpdate func() error) error {
	var joined, promoted, closed error
	if join != nil {
		joined = join()
	}
	if closePromotion != nil {
		promoted = closePromotion()
	}
	if closeUpdate != nil {
		closed = closeUpdate()
	}
	return port.UpdaterJoin(false, joined, promoted, closed)
}
