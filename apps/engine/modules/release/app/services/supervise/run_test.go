package supervise

import (
	"context"
	"slices"
	"testing"
	"testing/synctest"
	"time"

	clientport "github.com/legrch/farol/apps/engine/modules/release/app/ports/client"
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

func (d desktop) Tell(update.Status) {}

func (d desktop) Run(asked func()) update.Ended {
	time.Sleep(d.elapsed)
	return d.ended
}

type updater struct {
	checks       []time.Duration
	start        time.Time
	ready        int
	unavailable  bool
	blocked      bool
	slow         bool
	failure      bool
	pending      bool
	cancelled    bool
	installError error
	installs     int
	discards     int
	reopened     bool
}

func (u *updater) Place() update.Place {
	return update.Place{
		Framework: !u.unavailable,
		Feed:      true,
		Key:       true,
		Writable:  !u.blocked,
	}
}

func (u *updater) Check(ctx context.Context, offered func(update.Release) bool) (bool, error) {
	u.checks = append(u.checks, time.Since(u.start))
	if u.slow {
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
	return len(u.checks) == u.ready && offered(update.Release{
		Version: "1.1.0",
		Build:   "2",
	}), nil
}

func (u *updater) Install(ctx context.Context, reopen bool) error {
	u.reopened = reopen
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
		"drained":     {clean, updater{ready: 1}, 1},
		"unconfirmed": {update.Ended{}, updater{ready: 1}, 0},
		"failed exit": {update.Ended{
			Code:    42,
			Drained: true,
		}, updater{ready: 1}, 0},
		"no offer":        {clean, updater{}, 0},
		"failed check":    {clean, updater{failure: true}, 0},
		"check in flight": {clean, updater{pending: true}, 0},
		"install failure": {clean, updater{
			ready:        1,
			installError: context.DeadlineExceeded,
		}, 1},
	} {
		t.Run(name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				u := &tc.updater
				result, err := run(t, desktop{tc.ended, 2 * time.Minute}, u)
				if err != nil || result.Code != tc.ended.Code || u.installs != tc.installs || u.pending != u.cancelled || !slices.Equal(u.checks, []time.Duration{time.Minute}) {
					t.Fatalf("result %+v, error %v, updater %+v", result, err, u)
				}
				if u.reopened {
					t.Fatal("ordinary Quit reopened the app")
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
		u := &updater{
			ready: 2,
			slow:  true,
		}
		result, err := run(t, desktop{update.Ended{Drained: true}, 72 * time.Hour}, u)
		if err != nil || result.Code != 0 || u.installs != 1 || !slices.Equal(u.checks, []time.Duration{time.Minute, time.Minute + 24*time.Hour}) {
			t.Fatalf("result %+v, error %v, updater %+v", result, err, u)
		}
	})
}

func run(t *testing.T, child clientport.Desktop, u *updater) (*RunDesktopResult, error) {
	u.start = time.Now()
	s := New(Deps{
		Clock:   wall{},
		Updater: u,
		Installed: update.Release{
			Version: "1.0.0",
			Build:   "1",
		},
		Timers: wall{},
	}, child)
	return s.RunDesktop(t.Context())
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

type interactive struct {
	orders   []time.Duration
	statuses []update.Status
	ended    update.Ended
}

func (d *interactive) Run(asked func()) update.Ended {
	for _, pause := range d.orders {
		time.Sleep(pause)
		asked()
	}
	time.Sleep(time.Second)
	return d.ended
}

func (d *interactive) Tell(status update.Status) {
	d.statuses = append(d.statuses, status)
}

func TestOrders(t *testing.T) {
	idle := update.Status{State: update.Idle}
	checking := update.Status{State: update.Checking}
	current := update.Status{State: update.Current}
	ready := update.Status{
		State:   update.Ready,
		Version: "1.1.0",
	}
	blocked := update.Status{State: update.Blocked}
	for name, tc := range map[string]struct {
		updater  updater
		orders   []time.Duration
		checks   []time.Duration
		statuses []update.Status
	}{
		"first minute and daily reset": {
			updater{},
			[]time.Duration{time.Second, 24*time.Hour + time.Second},
			[]time.Duration{time.Second, time.Second + 24*time.Hour, time.Second*2 + 24*time.Hour},
			[]update.Status{idle, checking, current, checking, current, checking, current},
		},
		"two orders during download": {
			updater{
				ready: 1,
				slow:  true,
			},
			[]time.Duration{time.Second, time.Second, 0, 3 * time.Minute},
			[]time.Duration{time.Second},
			[]update.Status{idle, checking, checking, checking, ready, ready},
		},
		"ready":     {updater{ready: 1}, []time.Duration{time.Second, time.Second}, []time.Duration{time.Second}, []update.Status{idle, checking, ready, ready}},
		"failed":    {updater{failure: true}, []time.Duration{time.Second}, []time.Duration{time.Second}, []update.Status{idle, checking, {State: update.Failed}}},
		"cancelled": {updater{pending: true}, []time.Duration{time.Second}, []time.Duration{time.Second}, []update.Status{idle, checking}},
		"blocked":   {updater{blocked: true}, []time.Duration{time.Second}, nil, []update.Status{blocked, blocked}},
		"passive":   {updater{unavailable: true}, []time.Duration{time.Second}, nil, nil},
	} {
		t.Run(name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				d := &interactive{
					orders: tc.orders,
					ended: update.Ended{
						Drained: true,
						Restart: true,
					},
				}
				u := &tc.updater
				_, err := run(t, d, u)
				if err != nil || !slices.Equal(u.checks, tc.checks) || !slices.Equal(d.statuses, tc.statuses) || u.reopened != (u.ready == 1) {
					t.Fatalf("error %v, checks %v, statuses %+v, reopened %v", err, u.checks, d.statuses, u.reopened)
				}
			})
		})
	}
}

func (wall) Timer(d time.Duration) (<-chan time.Time, func() bool) {
	timer := time.NewTimer(d)
	return timer.C, timer.Stop
}

var _ clientport.Updater = NoUpdates{}

func TestNoUpdatesEnablesNothingAndStagesNothing(t *testing.T) {
	updater := NoUpdates{}
	if place := updater.Place(); place != (update.Place{}) || update.Enabled(place) {
		t.Fatal("updates enabled", place)
	}
	staged, err := updater.Check(context.Background(), func(update.Release) bool {
		t.Fatal("a release was offered")
		return true
	})
	if staged || err != nil {
		t.Fatal("staged", staged, err)
	}
	if err := updater.Install(context.Background(), true); err != nil {
		t.Fatal(err)
	}
	updater.Discard()
}
