package updater

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"time"

	"golang.org/x/sys/unix"

	"github.com/legrch/farol/apps/engine/modules/release/app/ports/client"
	"github.com/legrch/farol/apps/engine/modules/release/domain/delivery"
	"github.com/legrch/farol/apps/engine/modules/release/domain/updater"
	"github.com/legrch/farol/apps/engine/modules/release/infra/native/handoff"
	"github.com/legrch/farol/apps/engine/modules/release/infra/native/lock"
	"github.com/legrch/farol/apps/engine/modules/release/infra/native/route"
	"github.com/legrch/farol/apps/engine/modules/release/infra/native/slot"
)

// site is one home before its profile is claimed (client.ClosedSite). It holds
// the pinned directories and the promotion lease, and writes nothing.
type site struct {
	*initiatorState
	slotted
	parents   route.Parents
	readers   handoff.WorkReaders
	check     func(context.Context) error
	promotion *lock.Lease
	until     time.Time
	live      *handoff.Live
	pid       int
	asked     bool
	probe     client.UpdaterProbe
	gone      watched
}

var _ client.ClosedSite = (*site)(nil)

// installed measures the application below the pinned Applications.
func (t *site) installed(ctx context.Context) error {
	running, err := (slot.Installed{}).Source(ctx, t.parents.Applications, t.source)
	if err != nil {
		return coded(delivery.SourceChanged, err)
	}
	if t.admits != nil && !t.admits(running) {
		return coded(delivery.IdentitiesInvalid)
	}
	return nil
}

func (t *site) held(ctx context.Context) error {
	if err := t.check(ctx); err != nil {
		return err
	}
	if err := t.promotion.Verify(ctx); err != nil {
		return coded(delivery.PromotionBusy, err)
	}
	return nil
}

func (t *site) Pending(ctx context.Context) error {
	if err := t.held(ctx); err != nil {
		return err
	}
	if err := checkVacant(ctx, t.parents.State, t.parents.Update, t.parents.Applications); err != nil {
		return coded(delivery.OperationPending, err)
	}
	expiry, err := savedWork(ctx, t.readers, t.parents.State)
	if err != nil {
		return err
	}
	if err := grantEnded(ctx, t.parents.State, expiry); err != nil {
		return err
	}
	return t.held(ctx)
}

func (t *site) Selected(ctx context.Context) error {
	if t.files != nil {
		if err := t.files(ctx); err != nil {
			return err
		}
	}
	if err := t.installed(ctx); err != nil {
		return err
	}
	return t.held(ctx)
}

func (t *site) Desktop(ctx context.Context) (*updater.QuitRequest, error) {
	pid, receipt, err := handoff.Running(ctx, t.parents.State)
	if err != nil {
		return nil, coded(delivery.DesktopUnconfirmed, err)
	}
	if pid == 0 {
		return nil, nil
	}
	if t.live != nil || pid == os.Getpid() || t.waits == nil || t.open == nil || t.booted == nil || t.image == nil {
		return nil, coded(delivery.DesktopUnconfirmed)
	}
	if t.probe, err = t.open(pid); err != nil {
		return nil, coded(delivery.DesktopUnconfirmed, err)
	}
	desktop, err := t.waits.Measure(ctx, t.until, pid, t.probe, Clock{})
	if err != nil {
		return nil, coded(delivery.DesktopUnconfirmed, err)
	}
	waiter, err := t.waits.New(desktop.ProcessStart, t.probe, Clock{})
	if err != nil {
		return nil, coded(delivery.DesktopUnconfirmed, err)
	}
	live, err := handoff.NewLive(t.home, t.parents.Home, t.parents.State, handoff.Identity(t.parents.StateIdentity), pid, desktop.ProcessStart, waiter, t.until)
	if err != nil {
		return nil, coded(delivery.DesktopUnconfirmed, err)
	}
	// The marker must name this very process, not one that has its number now.
	if err := live.CaptureMarker(ctx); err != nil {
		return nil, coded(delivery.DesktopUnconfirmed, err)
	}
	if err := t.genuine(ctx, live, pid); err != nil {
		return nil, coded(delivery.DesktopUnconfirmed, err)
	}
	t.live, t.pid = live, pid
	t.gone = watched{open: t.open, until: t.until}
	return &updater.QuitRequest{PromotionHeld: true, Desktop: desktop, StartedAt: live.Started(), PreviousReceipt: receipt}, nil
}

// genuine refuses a process that only has the number and the start of the desktop:
// the marker must be of this very run of the machine, and the kernel must name an
// executable inside the selected application.
func (t *site) genuine(ctx context.Context, live *handoff.Live, pid int) error {
	if now, ok := t.booted(); !ok || !live.SameBoot(now) {
		return fail(false)
	}
	path, err := t.image(ctx, pid)
	if err != nil || filepath.Clean(path) != path || !strings.HasPrefix(path, slotOf(t.home, t.location)+"/") {
		return fail(false, err)
	}
	return nil
}

func (t *site) Quit(ctx context.Context, until time.Time, permit func() bool) (updater.Closure, error) {
	var zero updater.Closure
	if t.live == nil || t.asked || t.quit == nil || permit == nil {
		return zero, coded(delivery.DesktopChanged)
	}
	t.asked = true
	if err := t.held(ctx); err != nil {
		return zero, err
	}
	if err := t.live.CheckMarker(ctx); err != nil {
		return zero, coded(delivery.DesktopChanged, err)
	}
	if err := t.live.ConfirmIdentity(ctx); err != nil {
		return zero, coded(delivery.DesktopChanged, err)
	}
	if err := t.genuine(ctx, t.live, t.pid); err != nil {
		return zero, coded(delivery.DesktopChanged, err)
	}
	if !permit() {
		return zero, coded(delivery.PreflightExpired)
	}
	// The one signal. A process that ended by itself just now is waited for like
	// one that was asked: its receipt decides.
	if err := t.quit(t.pid); err != nil && !errors.Is(err, unix.ESRCH) {
		return zero, coded(delivery.ExitUnconfirmed, err)
	}
	// The exit, the closure and its second look at the process share one end.
	ctx, cancel := context.WithDeadline(ctx, until)
	defer cancel()
	t.gone.until = until
	if err := t.live.WaitExit(ctx, until); err != nil {
		return zero, coded(delivery.ExitUnconfirmed, err)
	}
	closure, err := t.live.Closure(ctx, &t.gone)
	if err = join(false, err, bound(ctx, until, time.Now)); err != nil {
		return zero, coded(delivery.QuitUnconfirmed, err)
	}
	return closure, nil
}

// finish joins the original observations before the claim of the profile.
func (t *site) finish() error {
	err := t.gone.finish()
	if t.probe != nil {
		err = join(false, err, t.probe.Join())
	}
	return err
}
