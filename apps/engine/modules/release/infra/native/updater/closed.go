package updater

import (
	"context"
	"time"

	"github.com/legrch/farol/apps/engine/modules/release/app/ports/client"
	release "github.com/legrch/farol/apps/engine/modules/release/domain"
	"github.com/legrch/farol/apps/engine/modules/release/domain/updater"
	"github.com/legrch/farol/apps/engine/modules/release/infra/native/handoff"
	"github.com/legrch/farol/apps/engine/modules/release/infra/native/probe"
)

// A single serialized callback owns these observations. Copies of LocalOwners
// cannot select a different receipt, resume after a failed observation or
// substitute a child after the original launch.
type observation struct {
	closure         func(context.Context, handoff.ProcessObserver) (updater.Closure, error)
	desktop, helper watched
	failed          bool
}

type watched struct {
	open  func(int) (client.UpdaterProbe, error)
	until time.Time
	probe client.UpdaterProbe
	pid   int
	start string
}

func newObservation(offline *handoff.Offline, until time.Time) *observation {
	open := func(pid int) (client.UpdaterProbe, error) { return probe.New(pid) }
	return &observation{closure: offline.Closure, desktop: watched{open: open, until: until}, helper: watched{open: open, until: until}}
}

// sample joins the original observation even if it timed out. A late cleanup
// never turns the failure into a positive observation.
func (w *watched) sample(ctx context.Context, pid int, start string) (client.ProcessObservation, error) {
	if pid < 2 || pid > 2147483647 || start == "" || w.open == nil || bound(ctx, w.until, time.Now) != nil {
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
	if err = join(false, err, w.probe.Join(), bound(ctx, w.until, time.Now)); err != nil {
		return client.ProcessObservation{}, err
	}
	return result, nil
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
		return zero, fail(s.spent, err)
	}
	if err := check(ctx); err != nil {
		return zero, fail(s.spent, err)
	}
	accepted = true
	return proof, nil
}
