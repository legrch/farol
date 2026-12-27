package updater

import (
	"context"
	"errors"
	"os"
	"time"

	"github.com/legrch/farol/apps/engine/modules/release/app/ports/client"
	release "github.com/legrch/farol/apps/engine/modules/release/domain"
	"github.com/legrch/farol/apps/engine/modules/release/domain/delivery"
	"github.com/legrch/farol/apps/engine/modules/release/domain/selection"
	"github.com/legrch/farol/apps/engine/modules/release/domain/updater"
	"github.com/legrch/farol/apps/engine/modules/release/infra/native/handoff"
	"github.com/legrch/farol/apps/engine/modules/release/infra/native/probe"
	"github.com/legrch/farol/apps/engine/modules/release/infra/native/slot"
)

var _ client.LocalUpdateOwner = (*LocalOwners)(nil)

// LocalSource only exposes paths established while pinning this profile.
func (o *LocalOwners) LocalSource(ctx context.Context, expected release.Build) (string, string, string, selection.Running, error) {
	running, err := o.Source(ctx, expected)
	if err != nil || o.local.home == "" || o.local.root == "" || o.local.slotPath == "" {
		return "", "", "", selection.Running{}, fail(false, err)
	}
	return o.local.home, o.local.root, o.local.slotPath, running, nil
}

// OfflineOwnership is available only in the lifetime-claim callback and
// before transferring either lease. The caller separately owns delivery.
func (o *LocalOwners) OfflineOwnership(ctx context.Context, root, slot string) (updater.ClosedOwnership, error) {
	if o == nil || o.local == nil || o.local.drain == nil || root == "" || slot == "" || o.local.root != root || o.local.slotPath != slot {
		return updater.ClosedOwnership{}, fail(false)
	}
	if err := o.Check(ctx); err != nil {
		return updater.ClosedOwnership{}, err
	}
	return updater.ClosedOwnership{ProfileHeld: true, PromotionHeld: true, SlotHeld: true}, nil
}

// Source reads only Farol.app below the parent's original Applications
// descriptor. The caller supplies the approved baseline, never a path.
func (o *LocalOwners) Source(ctx context.Context, approved release.Build) (selection.Running, error) {
	if o == nil || o.local == nil || o.local.drain == nil || o.local.applications == nil {
		return selection.Running{}, fail(false)
	}
	if err := o.Check(ctx); err != nil {
		return selection.Running{}, err
	}
	running, err := (slot.Installed{}).Source(ctx, o.local.applications, approved)
	if err != nil {
		return selection.Running{}, err
	}
	if err = o.Check(ctx); err != nil {
		return selection.Running{}, err
	}
	return running, nil
}

// SavedWork checks the strict outer command and backup admission against
// this exact held state, inside the existing Computer drain.
func (o *LocalOwners) SavedWork(ctx context.Context, root string) (*int64, error) {
	if o == nil || o.local == nil || o.local.drain == nil || root == "" || root != o.local.root {
		return nil, fail(false)
	}
	if err := o.Check(ctx); err != nil {
		return nil, err
	}
	expiry, err := savedWork(ctx, o.local.readers, o.local.state)
	if err != nil {
		return nil, err
	}
	if err = o.Check(ctx); err != nil {
		return nil, err
	}
	return expiry, nil
}

// savedWork says which of the two refusals it is: work that waits for a running
// owner, or records that nobody can read.
func savedWork(ctx context.Context, readers handoff.WorkReaders, state *os.File) (*int64, error) {
	expiry, err := readers.Inspect(ctx, state)
	if errors.Is(err, handoff.ErrWorkPending) {
		return nil, coded(delivery.WorkPending, err)
	}
	if err != nil {
		return nil, coded(delivery.WorkUnreadable, err)
	}
	return expiry, nil
}

// grantEnded refuses while a task of the retired journal may still use the saved
// route that ends at expiry.
func grantEnded(ctx context.Context, state *os.File, expiry *int64) error {
	now, ok := (Clock{}).Milliseconds()
	if !ok {
		return fail(false)
	}
	grant := updater.TaskGrant{NowMS: now, ExpiresMS: expiry}
	if grant.Expired() {
		return nil
	}
	count, newest, err := handoff.LegacyTasks(ctx, state)
	if err != nil {
		return coded(delivery.WorkUnreadable, err)
	}
	if !grant.Clear(count, newest) {
		return coded(delivery.WorkPending)
	}
	return nil
}

// LegacyTasks never opens a profile chosen by the caller. The route and
// both leases must still match after the original journal has been read.
func (o *LocalOwners) LegacyTasks(ctx context.Context) (int, int64, error) {
	if err := o.Check(ctx); err != nil {
		return 0, 0, err
	}
	count, newest, err := handoff.LegacyTasks(ctx, o.local.state)
	if err != nil {
		return 0, 0, err
	}
	if err := o.Check(ctx); err != nil {
		return 0, 0, err
	}
	return count, newest, nil
}

// A single serialized callback owns these observations. Copies of LocalOwners
// cannot select a different receipt, resume after a failed observation or
// substitute a child after the original launch.
type observation struct {
	closure         func(context.Context, handoff.ProcessObserver) (updater.Closure, error)
	desktop, helper watched
	failed          bool
}

type watched struct {
	open    func(int) (client.UpdaterProbe, error)
	until   time.Time
	probe   client.UpdaterProbe
	pending chan error
	pid     int
	start   string
}

func newObservation(offline *handoff.Offline, until time.Time) *observation {
	open := func(pid int) (client.UpdaterProbe, error) { return probe.New(pid) }
	return &observation{closure: offline.Closure, desktop: watched{open: open, until: until}, helper: watched{open: open, until: until}}
}

// finish runs in the local owner's teardown after the exchange has closed
// its pipes, but before releasing the borrowed route or any remaining lock.
func (w *watched) finish() error {
	if w.pending == nil {
		return nil
	}
	err := <-w.pending
	w.pending = nil
	return err
}

func (v *observation) finish() error {
	if v == nil {
		return nil
	}
	return join(true, v.desktop.finish(), v.helper.finish())
}

// sample never waits for a stalled Join past the exchange's deadline. A
// failed observation leaves custody with finish and cannot become a success.
func (w *watched) sample(ctx context.Context, pid int, start string) (client.ProcessObservation, error) {
	if w.pending != nil || pid < 2 || pid > 2147483647 || start == "" || w.open == nil || bound(ctx, w.until, time.Now) != nil {
		return client.ProcessObservation{}, fail(false)
	}
	if w.probe == nil {
		p, err := w.open(pid)
		if err != nil || p == nil {
			return client.ProcessObservation{}, fail(false, err)
		}
		w.probe, w.pid, w.start = p, pid, start
	}
	if w.pid != pid || w.start != start {
		return client.ProcessObservation{}, fail(false)
	}
	result, err := w.probe.Observe(ctx, w.until)
	pending := make(chan error, 1)
	w.pending = pending
	go func(p client.UpdaterProbe) { pending <- p.Join() }(w.probe)
	if err != nil {
		return client.ProcessObservation{}, err
	}
	active, cancel := context.WithDeadline(ctx, w.until)
	defer cancel()
	select {
	case <-active.Done():
		return client.ProcessObservation{}, fail(false, active.Err())
	case err = <-pending:
		w.pending = nil
		if err = join(false, err, bound(ctx, w.until, time.Now)); err != nil {
			return client.ProcessObservation{}, err
		}
		return result, nil
	}
}

func (w *watched) Observe(ctx context.Context, pid int, start string) (handoff.ProcessState, error) {
	return processResult(w.sample(ctx, pid, start))
}

// ObserveOffline supplies the same check for admission and delivery.Handoff.
// Before continuation the identified helper must still be the original live
// process. After transfer only its absence is admissible, alongside the
// sender's separate retained Wait, journal and installed-slot checks.
func (o *LocalOwners) ObserveOffline(ctx context.Context, child release.HelperSelfIdentity) (updater.Closure, error) {
	var zero updater.Closure
	if o == nil || o.local == nil || o.local.observation == nil {
		return zero, fail(false)
	}
	s := o.local
	v := s.observation
	if v.failed {
		return zero, fail(s.spent)
	}
	accepted := false
	defer func() {
		if !accepted {
			v.failed = true
		}
	}()
	if v.closure == nil || child.PID > 2147483647 || child != s.child || (s.spent && !s.exchanging && !s.transferred) || (s.transferred && child.PID <= 1) {
		return zero, fail(s.spent)
	}
	check := o.Check
	if s.spent {
		// During the exchange both gates are already held by StartOwned.
		// Afterwards their descriptions were transferred to the child.
		check = o.CheckProfile
	}
	if err := check(ctx); err != nil {
		return zero, fail(s.spent, err)
	}
	if child != (release.HelperSelfIdentity{}) {
		measured, err := v.helper.sample(ctx, int(child.PID), child.ProcessStart)
		if err != nil {
			return zero, fail(true, err)
		}
		if s.transferred {
			if measured.Presence != client.ProcessAbsent || measured.Start != "" {
				return zero, fail(true)
			}
		} else if !s.exchanging || measured.Presence != client.ProcessPresent || measured.Start != child.ProcessStart {
			return zero, fail(true)
		}
	}
	// A marker created during the helper probe must still refuse this check.
	proof, err := v.closure(ctx, &v.desktop)
	if err != nil {
		return zero, fail(s.spent, delivery.Refuse(delivery.ClosureUnconfirmed), err)
	}
	if err := check(ctx); err != nil {
		return zero, fail(s.spent, err)
	}
	accepted = true
	return proof, nil
}
