package supervise

import (
	"context"
	"slices"
	"testing"
	"testing/synctest"
	"time"

	"github.com/legrch/farol/apps/engine/modules/release/domain/update"
)

type wall struct{}

func (wall) Now() time.Time {
	return time.Now()
}

type desktop struct {
	ended   update.Ended
	elapsed time.Duration
}

func (d desktop) Run() update.Ended {
	time.Sleep(d.elapsed)
	return d.ended
}

type updater struct {
	checks             []time.Duration
	start              time.Time
	ready              int
	unavailable        bool
	failure            bool
	pending            bool
	cancelled          bool
	installError       error
	installs, discards int
}

func (u *updater) Place() update.Place {
	return update.Place{Framework: !u.unavailable, Feed: true, Key: true, Writable: true}
}

func (u *updater) Check(ctx context.Context, offered func(update.Release) bool) (bool, error) {
	u.checks = append(u.checks, time.Since(u.start))
	if u.ready == 2 {
		time.Sleep(2 * time.Minute)
	}
	if u.pending {
		<-ctx.Done()
		u.cancelled = true
		return false, ctx.Err()
	}
	if u.failure {
		return true, context.DeadlineExceeded
	}
	return len(u.checks) == u.ready && offered(update.Release{Version: "1.1.0", Build: "2"}), nil
}

func (u *updater) Install(ctx context.Context) error {
	u.installs++
	return u.installError
}

func (u *updater) Discard() {
	u.discards++
}

func TestRun(t *testing.T) {
	clean := update.Ended{Drained: true}
	for name, tc := range map[string]struct {
		ended    update.Ended
		updater  updater
		installs int
	}{
		"drained":         {clean, updater{ready: 1}, 1},
		"unconfirmed":     {update.Ended{}, updater{ready: 1}, 0},
		"failed exit":     {update.Ended{Code: 42, Drained: true}, updater{ready: 1}, 0},
		"no offer":        {clean, updater{}, 0},
		"failed check":    {clean, updater{failure: true}, 0},
		"check in flight": {clean, updater{pending: true}, 0},
		"install failure": {clean, updater{ready: 1, installError: context.DeadlineExceeded}, 1},
	} {
		t.Run(name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				u := &tc.updater
				result, err := run(t, desktop{tc.ended, 2 * time.Minute}, u)
				if err != nil || result.Code != tc.ended.Code || u.installs != tc.installs || u.pending != u.cancelled || !slices.Equal(u.checks, []time.Duration{time.Minute}) {
					t.Fatalf("result %+v, error %v, updater %+v", result, err, u)
				}
				if (u.installs == 0 || u.installError != nil) != (u.discards == 1) {
					t.Fatalf("discard calls %d", u.discards)
				}
			})
		})
	}
}

func TestRunStopsCheckingAfterStaging(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		u := &updater{ready: 2}
		result, err := run(t, desktop{update.Ended{Drained: true}, 72 * time.Hour}, u)
		if err != nil || result.Code != 0 || u.installs != 1 || !slices.Equal(u.checks, []time.Duration{time.Minute, time.Minute + 24*time.Hour}) {
			t.Fatalf("result %+v, error %v, updater %+v", result, err, u)
		}
	})
}

func TestRunEndsBeforeFirstCheck(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		u := &updater{ready: 1}
		result, err := run(t, desktop{update.Ended{Code: 79}, time.Second}, u)
		if err != nil || result.Code != 79 || len(u.checks) != 0 || u.installs != 0 {
			t.Fatalf("result %+v, error %v, updater %+v", result, err, u)
		}
	})
}

func run(t *testing.T, child desktop, u *updater) (*RunResult, error) {
	u.start = time.Now()
	s := New(Deps{Clock: wall{}, Desktop: child, Updater: u, Installed: update.Release{Version: "1.0.0", Build: "1"}, Wait: func(ctx context.Context, d time.Duration) error {
		select {
		case <-time.After(d):
			return nil
		case <-ctx.Done():
			return ctx.Err()
		}
	}})
	return s.Run(t.Context(), RunCommand{})
}

func TestRunInAnUnsupportedPlace(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		u := &updater{unavailable: true}
		result, err := run(t, desktop{update.Ended{Drained: true}, 72 * time.Hour}, u)
		if err != nil || result.Code != 0 || len(u.checks) != 0 || u.installs != 0 {
			t.Fatalf("result %+v, error %v, updater %+v", result, err, u)
		}
	})
}
