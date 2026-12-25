package wait_test

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/legrch/farol/apps/engine/modules/release/app/ports/client"
	"github.com/legrch/farol/apps/engine/modules/release/app/services/wait"
	release "github.com/legrch/farol/apps/engine/modules/release/domain"
	updaterdomain "github.com/legrch/farol/apps/engine/modules/release/domain/updater"
)

const birth = "Thu Oct 15 12:34:56 2026"

var epoch = time.Unix(1000, 0)

type probeFunc func(context.Context, time.Time) (client.ProcessObservation, error)

func (f probeFunc) Observe(ctx context.Context, until time.Time) (client.ProcessObservation, error) {
	return f(ctx, until)
}
func (probeFunc) Absent() bool { return false }

// absentAfter answers "no such process" from its nth ask on.
type absentAfter struct {
	probeFunc
	asks, from int
}

func (p *absentAfter) Absent() bool {
	p.asks++
	return p.asks >= p.from
}

type clock struct {
	mu      sync.Mutex
	now     time.Time
	sleeps  []time.Duration
	onNow   func()
	onSleep func(context.Context, time.Duration) error
}

func (c *clock) Now() time.Time {
	c.mu.Lock()
	now := c.now
	c.mu.Unlock()
	if c.onNow != nil {
		c.onNow()
	}
	return now
}

func (c *clock) advance(d time.Duration) {
	c.mu.Lock()
	c.now = c.now.Add(d)
	c.mu.Unlock()
}

func (c *clock) Sleep(ctx context.Context, d time.Duration) error {
	c.mu.Lock()
	c.sleeps = append(c.sleeps, d)
	c.mu.Unlock()
	if c.onSleep != nil {
		return c.onSleep(ctx, d)
	}
	c.advance(d)
	return nil
}

func present(start string) client.ProcessObservation {
	return client.ProcessObservation{Presence: client.ProcessPresent, Start: start}
}

func absent() client.ProcessObservation {
	return client.ProcessObservation{Presence: client.ProcessAbsent}
}

func checkFailure(t *testing.T, err error, code string, uncertain bool) {
	t.Helper()
	var f *wait.Failure
	if !errors.As(err, &f) || f == nil || f.Code != code || f.Uncertain != uncertain || err.Error() != code {
		t.Fatalf("got %v (%#v), want %s uncertain=%v", err, f, code, uncertain)
	}
}

func service(t *testing.T, p client.ProcessProbe, c client.ProcessWaitClock) *wait.Service {
	t.Helper()
	s, err := wait.New(birth, p, c)
	if err != nil {
		t.Fatal(err)
	}
	return s
}

func confirmed(t *testing.T, p client.ProcessProbe, c client.ProcessWaitClock) *wait.Service {
	t.Helper()
	var first atomic.Bool
	s := service(t, probeFunc(func(ctx context.Context, until time.Time) (client.ProcessObservation, error) {
		if first.CompareAndSwap(false, true) {
			return present(birth), nil
		}
		return p.Observe(ctx, until)
	}), c)
	if err := confirmIdentity(s, context.Background(), epoch.Add(time.Second)); err != nil {
		t.Fatal(err)
	}
	return s
}

func TestConstructorAndPreflightHaveNoObservationEffects(t *testing.T) {
	var calls atomic.Int32
	p := probeFunc(func(context.Context, time.Time) (client.ProcessObservation, error) {
		calls.Add(1)
		return present(birth), nil
	})
	c := &clock{now: epoch, onNow: func() { t.Fatal("constructor called clock") }}
	for _, value := range []string{"", " padded", "padded ", "a\nb", "a\x00b", "a\u0085b", "a\u2028b", "a\u2029b", string([]byte{0xff}), strings.Repeat("x", 129), strings.Repeat("é", 65)} {
		if s, err := wait.New(value, p, c); s != nil {
			t.Fatal("invalid constructor returned service")
		} else {
			checkFailure(t, err, "process_input", false)
		}
	}
	for _, value := range []string{birth, strings.Repeat("é", 64), "a  b"} {
		if _, err := wait.New(value, p, c); err != nil {
			t.Fatal(err)
		}
	}
	_, err := wait.New(birth, nil, c)
	checkFailure(t, err, "process_dependency", false)
	_, err = wait.New(birth, p, nil)
	checkFailure(t, err, "process_dependency", false)
	c = &clock{now: epoch}
	canceled, cancel := context.WithCancel(context.Background())
	cancel()
	for _, tt := range []struct {
		ctx   context.Context
		until time.Time
		code  string
	}{
		{nil, epoch.Add(time.Second), "process_input"},
		{context.Background(), time.Time{}, "process_input"},
		{context.Background(), epoch, "process_unknown"},
		{context.Background(), epoch.Add(-time.Second), "process_unknown"},
		{canceled, epoch.Add(time.Second), "context_cancelled"},
	} {
		_, err := wait.Capture(tt.ctx, tt.until, p, c)
		checkFailure(t, err, tt.code, false)
		s := service(t, p, c)
		checkFailure(t, confirmIdentity(s, tt.ctx, tt.until), tt.code, false)
		checkFailure(t, confirmIdentity(s, context.Background(), epoch.Add(time.Second)), "process_consumed", false)
		checkFailure(t, waitExit(s, context.Background(), epoch.Add(time.Second)), "process_identity", false)
	}
	_, err = wait.Capture(context.Background(), epoch.Add(time.Second), nil, c)
	checkFailure(t, err, "process_dependency", false)
	_, err = wait.Capture(context.Background(), epoch.Add(time.Second), p, nil)
	checkFailure(t, err, "process_dependency", false)
	var zero wait.Service
	var missing *wait.Service
	for _, s := range []*wait.Service{&zero, missing} {
		checkFailure(t, confirmIdentity(s, context.Background(), epoch.Add(time.Second)), "process_dependency", false)
		checkFailure(t, waitExit(s, context.Background(), epoch.Add(time.Second)), "process_dependency", false)
	}
	if calls.Load() != 0 {
		t.Fatalf("preflight observed %d times", calls.Load())
	}
}

func TestCaptureValidatesEveryObservationAndPreservesBytes(t *testing.T) {
	for _, o := range []client.ProcessObservation{
		{}, absent(), {Presence: client.ProcessPresence(99)},
		{Presence: client.ProcessAbsent, Start: birth}, {Presence: client.ProcessUnknown, Start: birth},
		present(""), present(" x"), present("x\tq"), present("x\nq"), present("x\u0085q"), present("x\u2028q"), present("x\u2029q"),
		present(string([]byte{0xff})), present(strings.Repeat("x", 129)), present(strings.Repeat("é", 65)),
	} {
		t.Run(fmt.Sprintf("%d/%q", o.Presence, o.Start), func(t *testing.T) {
			p := probeFunc(func(context.Context, time.Time) (client.ProcessObservation, error) { return o, nil })
			got, err := wait.Capture(context.Background(), epoch.Add(time.Second), p, &clock{now: epoch})
			if got != "" {
				t.Fatal("invalid observation leaked token")
			}
			checkFailure(t, err, "process_unknown", false)
		})
	}
	for _, expected := range []string{birth, strings.Repeat("é", 64), "two  spaces"} {
		p := probeFunc(func(context.Context, time.Time) (client.ProcessObservation, error) { return present(expected), nil })
		got, err := wait.Capture(context.Background(), epoch.Add(time.Second), p, &clock{now: epoch})
		if got != expected || err != nil {
			t.Fatalf("capture got %q %v", got, err)
		}
	}
}

func TestConfirmationWitnessIsStickyAndBoundToTheOriginalProbe(t *testing.T) {
	for _, o := range []client.ProcessObservation{absent(), present("another birth"), {}} {
		var calls atomic.Int32
		p := probeFunc(func(context.Context, time.Time) (client.ProcessObservation, error) {
			calls.Add(1)
			return o, nil
		})
		s := service(t, p, &clock{now: epoch})
		code := "process_identity"
		if o.Presence == client.ProcessUnknown {
			code = "process_unknown"
		}
		checkFailure(t, waitExit(s, context.Background(), epoch.Add(time.Second)), "process_identity", false)
		checkFailure(t, confirmIdentity(s, context.Background(), epoch.Add(time.Second)), code, false)
		checkFailure(t, confirmIdentity(s, context.Background(), epoch.Add(time.Second)), "process_consumed", false)
		checkFailure(t, waitExit(s, context.Background(), epoch.Add(time.Second)), "process_identity", false)
		if calls.Load() != 1 {
			t.Fatalf("sticky confirmation made %d probes", calls.Load())
		}
	}
	var calls atomic.Int32
	p := probeFunc(func(context.Context, time.Time) (client.ProcessObservation, error) {
		if calls.Add(1) == 1 {
			return present(birth), nil
		}
		return absent(), nil
	})
	c := &clock{now: epoch}
	s := service(t, p, c)
	copyBefore := *s
	if err := confirmIdentity(s, context.Background(), epoch.Add(time.Second)); err != nil {
		t.Fatal(err)
	}
	copyAfter := *s
	other := service(t, p, c)
	checkFailure(t, waitExit(other, context.Background(), epoch.Add(time.Second)), "process_identity", false)
	checkFailure(t, confirmIdentity(&copyBefore, context.Background(), epoch.Add(time.Second)), "process_consumed", false)
	if err := waitExit(&copyAfter, context.Background(), epoch.Add(time.Second)); err != nil {
		t.Fatal(err)
	}
	for _, v := range []*wait.Service{s, &copyBefore, &copyAfter} {
		checkFailure(t, waitExit(v, context.Background(), epoch.Add(time.Second)), "process_consumed", false)
	}
	if calls.Load() != 2 || len(c.sleeps) != 0 {
		t.Fatal("immediate exit did extra work")
	}
}

func TestWaitPreservesAbsoluteBudgetAndClampsEverySleep(t *testing.T) {
	c := &clock{now: epoch}
	until := epoch.Add(250 * time.Millisecond)
	var polls int
	p := probeFunc(func(ctx context.Context, got time.Time) (client.ProcessObservation, error) {
		polls++
		if got != until {
			t.Fatalf("renewed probe budget: %v want %v", got, until)
		}
		if polls == 1 {
			c.advance(30 * time.Millisecond)
		}
		return present(birth), nil
	})
	s := confirmed(t, p, c)
	checkFailure(t, waitExit(s, context.Background(), until), "process_running", false)
	want := []time.Duration{100 * time.Millisecond, 100 * time.Millisecond, 20 * time.Millisecond}
	if fmt.Sprint(c.sleeps) != fmt.Sprint(want) || polls != 3 || c.Now() != until {
		t.Fatalf("polls=%d sleeps=%v now=%v", polls, c.sleeps, c.Now())
	}
	checkFailure(t, waitExit(s, context.Background(), until.Add(time.Second)), "process_consumed", false)
}

type deadlineContext struct {
	context.Context
	end time.Time
}

func (c deadlineContext) Deadline() (time.Time, bool) { return c.end, true }

func TestEarlierContextDeadlineDoesNotReplaceTheOriginalProbeArgument(t *testing.T) {
	c := &clock{now: epoch}
	until := epoch.Add(time.Second)
	early := epoch.Add(35 * time.Millisecond)
	ctx := deadlineContext{context.Background(), early}
	p := probeFunc(func(gotCtx context.Context, gotUntil time.Time) (client.ProcessObservation, error) {
		if gotCtx != ctx || gotUntil != until {
			t.Fatal("changed caller context or original absolute deadline")
		}
		return present(birth), nil
	})
	s := confirmed(t, p, c)
	checkFailure(t, waitExit(s, ctx, until), "process_running", false)
	if len(c.sleeps) != 1 || c.sleeps[0] != 35*time.Millisecond {
		t.Fatalf("context budget not clamped: %v", c.sleeps)
	}
	_, err := wait.Capture(ctx, until, p, c)
	checkFailure(t, err, "process_unknown", false)
}

func TestLateResultsCannotEstablishIdentityExitReuseOrRunning(t *testing.T) {
	for _, o := range []client.ProcessObservation{absent(), present(birth), present("new birth")} {
		for _, method := range []string{"capture", "confirm", "wait"} {
			t.Run(fmt.Sprintf("%s/%d/%s", method, o.Presence, o.Start), func(t *testing.T) {
				c := &clock{now: epoch}
				p := probeFunc(func(context.Context, time.Time) (client.ProcessObservation, error) {
					c.advance(time.Second)
					return o, nil
				})
				var err error
				switch method {
				case "capture":
					var got string
					got, err = wait.Capture(context.Background(), epoch.Add(time.Second), p, c)
					if got != "" {
						t.Fatal("late token escaped")
					}
				case "confirm":
					s := service(t, p, c)
					err = confirmIdentity(s, context.Background(), epoch.Add(time.Second))
					checkFailure(t, waitExit(s, context.Background(), epoch.Add(2*time.Second)), "process_identity", false)
				case "wait":
					s := confirmed(t, p, c)
					err = waitExit(s, context.Background(), epoch.Add(time.Second))
				}
				checkFailure(t, err, "process_unknown", true)
			})
		}
	}
}

func TestExpiryAtFinalSuccessBoundaryCannotPublishAWitnessOrExit(t *testing.T) {
	for _, method := range []string{"capture", "confirm", "wait"} {
		t.Run(method, func(t *testing.T) {
			c := &clock{now: epoch}
			p := probeFunc(func(context.Context, time.Time) (client.ProcessObservation, error) {
				if method == "wait" {
					return absent(), nil
				}
				return present(birth), nil
			})
			var s *wait.Service
			if method == "wait" {
				s = confirmed(t, p, c)
			} else {
				s = service(t, p, c)
			}
			var checks int
			c.onNow = func() {
				checks++
				// The clock returns the third check's in-budget value while
				// advancing time before the final success check can occur.
				if checks == 3 {
					c.advance(time.Second)
				}
			}
			var err error
			switch method {
			case "capture":
				var got string
				got, err = wait.Capture(context.Background(), epoch.Add(time.Second), p, c)
				if got != "" {
					t.Fatal("expired capture published token")
				}
				checkFailure(t, waitExit(s, context.Background(), epoch.Add(2*time.Second)), "process_identity", false)
			case "confirm":
				err = confirmIdentity(s, context.Background(), epoch.Add(time.Second))
				checkFailure(t, waitExit(s, context.Background(), epoch.Add(2*time.Second)), "process_identity", false)
			case "wait":
				err = waitExit(s, context.Background(), epoch.Add(time.Second))
			}
			checkFailure(t, err, "process_unknown", true)
		})
	}
}

func TestObservationFailureClassificationAndNoAbsenceFromError(t *testing.T) {
	var typedNil *release.ProcessProbeFailure
	for _, tt := range []struct {
		err       error
		code      string
		uncertain bool
	}{
		{&release.ProcessProbeFailure{Kind: release.ProcessProbeUnknown}, "process_unknown", false},
		{&release.ProcessProbeFailure{Kind: release.ProcessProbeInput}, "process_unknown", false},
		{&release.ProcessProbeFailure{Kind: release.ProcessProbeCanceled}, "context_cancelled", true},
		{&release.ProcessProbeFailure{Kind: release.ProcessProbeDeadline}, "process_unknown", true},
		{&release.ProcessProbeFailure{Kind: release.ProcessProbeCleanupUnknown}, "process_unknown", true},
		{&release.ProcessProbeFailure{Kind: release.ProcessProbeFailureKind(99)}, "process_unknown", true},
		{errors.New("private native details"), "process_unknown", true},
		{context.Canceled, "context_cancelled", true},
		{context.DeadlineExceeded, "process_unknown", true},
		{typedNil, "process_unknown", true},
	} {
		p := probeFunc(func(context.Context, time.Time) (client.ProcessObservation, error) {
			return absent(), fmt.Errorf("wrapped: %w", tt.err)
		})
		_, err := wait.Capture(context.Background(), epoch.Add(time.Second), p, &clock{now: epoch})
		checkFailure(t, err, tt.code, tt.uncertain)
		s := confirmed(t, p, &clock{now: epoch})
		checkFailure(t, waitExit(s, context.Background(), epoch.Add(time.Second)), tt.code, tt.uncertain)
	}
	// An earlier completed matching poll cannot make a later unknown probe running.
	c := &clock{now: epoch}
	var count int
	p := probeFunc(func(context.Context, time.Time) (client.ProcessObservation, error) {
		count++
		if count == 1 {
			return present(birth), nil
		}
		c.advance(time.Second)
		return absent(), &release.ProcessProbeFailure{Kind: release.ProcessProbeDeadline}
	})
	s := confirmed(t, p, c)
	checkFailure(t, waitExit(s, context.Background(), epoch.Add(time.Second)), "process_unknown", true)
}

func TestWaitRejectsReuseAndConsumesFailedOrInvalidWait(t *testing.T) {
	for _, o := range []client.ProcessObservation{present("new birth"), {}, {Presence: client.ProcessAbsent, Start: birth}} {
		var calls int
		p := probeFunc(func(context.Context, time.Time) (client.ProcessObservation, error) { calls++; return o, nil })
		s := confirmed(t, p, &clock{now: epoch})
		code := "process_unknown"
		if o.Presence == client.ProcessPresent {
			code = "process_reused"
		}
		checkFailure(t, waitExit(s, context.Background(), epoch.Add(time.Second)), code, false)
		checkFailure(t, waitExit(s, context.Background(), epoch.Add(time.Second)), "process_consumed", false)
		if calls != 1 {
			t.Fatal("failed wait repeated a probe")
		}
	}
	canceled, cancel := context.WithCancel(context.Background())
	cancel()
	for _, tt := range []struct {
		ctx   context.Context
		until time.Time
		code  string
	}{
		{nil, epoch.Add(time.Second), "process_input"},
		{context.Background(), time.Time{}, "process_input"},
		{context.Background(), epoch, "process_unknown"},
		{canceled, epoch.Add(time.Second), "context_cancelled"},
	} {
		p := probeFunc(func(context.Context, time.Time) (client.ProcessObservation, error) {
			t.Fatal("invalid wait probed")
			return absent(), nil
		})
		s := confirmed(t, p, &clock{now: epoch})
		checkFailure(t, waitExit(s, tt.ctx, tt.until), tt.code, false)
		checkFailure(t, waitExit(s, context.Background(), epoch.Add(time.Second)), "process_consumed", false)
	}
}

func TestCancellationAfterProbeOrSleepRefusesSuccess(t *testing.T) {
	for _, method := range []string{"capture", "confirm", "wait", "sleep", "now"} {
		t.Run(method, func(t *testing.T) {
			ctx, cancel := context.WithCancel(context.Background())
			defer cancel()
			c := &clock{now: epoch}
			p := probeFunc(func(context.Context, time.Time) (client.ProcessObservation, error) {
				if method != "sleep" {
					cancel()
					return absent(), nil
				}
				return present(birth), nil
			})
			var err error
			switch method {
			case "capture":
				_, err = wait.Capture(ctx, epoch.Add(time.Second), p, c)
			case "confirm":
				err = confirmIdentity(service(t, p, c), ctx, epoch.Add(time.Second))
			case "wait", "sleep":
				s := confirmed(t, p, c)
				c.onSleep = func(context.Context, time.Duration) error { cancel(); return context.Canceled }
				err = waitExit(s, ctx, epoch.Add(time.Second))
			case "now":
				c.onNow = cancel
				_, err = wait.Capture(ctx, epoch.Add(time.Second), p, c)
			}
			checkFailure(t, err, "context_cancelled", method != "now")
		})
	}
}

func TestSleepFailureAndLateSleepNeverTriggerAnotherProbe(t *testing.T) {
	for _, sleepErr := range []error{nil, errors.New("timer failed"), context.DeadlineExceeded} {
		c := &clock{now: epoch}
		c.onSleep = func(context.Context, time.Duration) error { c.advance(time.Second); return sleepErr }
		var calls int
		p := probeFunc(func(context.Context, time.Time) (client.ProcessObservation, error) {
			calls++
			return present(birth), nil
		})
		s := confirmed(t, p, c)
		err := waitExit(s, context.Background(), epoch.Add(time.Second))
		if sleepErr == nil {
			checkFailure(t, err, "process_running", false)
		} else {
			checkFailure(t, err, "process_unknown", true)
		}
		if calls != 1 {
			t.Fatal("late sleep polled again")
		}
	}
}

func TestConcurrentConfirmationAndWaitReserveBeforeCallingPorts(t *testing.T) {
	for _, method := range []string{"confirm", "wait"} {
		t.Run(method, func(t *testing.T) {
			entered, release := make(chan struct{}), make(chan struct{})
			var calls atomic.Int32
			p := probeFunc(func(context.Context, time.Time) (client.ProcessObservation, error) {
				calls.Add(1)
				close(entered)
				<-release
				if method == "confirm" {
					return present(birth), nil
				}
				return absent(), nil
			})
			c := &clock{now: epoch}
			var s *wait.Service
			if method == "confirm" {
				s = service(t, p, c)
			} else {
				s = confirmed(t, p, c)
			}
			invoke := func() error {
				if method == "confirm" {
					return confirmIdentity(s, context.Background(), epoch.Add(time.Second))
				}
				return waitExit(s, context.Background(), epoch.Add(time.Second))
			}
			first := make(chan error, 1)
			go func() { first <- invoke() }()
			<-entered
			others := make(chan error, 16)
			for range 16 {
				go func() { others <- invoke() }()
			}
			for range 16 {
				checkFailure(t, <-others, "process_consumed", false)
			}
			if method == "confirm" {
				checkFailure(t, waitExit(s, context.Background(), epoch.Add(time.Second)), "process_identity", false)
			}
			close(release)
			if err := <-first; err != nil {
				t.Fatal(err)
			}
			if calls.Load() != 1 {
				t.Fatalf("concurrent calls observed %d times", calls.Load())
			}
		})
	}
}

func TestReentrantProbeClockAndSleepNeverHoldServiceGate(t *testing.T) {
	c := &clock{now: epoch}
	var s *wait.Service
	var phase int
	p := probeFunc(func(context.Context, time.Time) (client.ProcessObservation, error) {
		checkFailure(t, confirmIdentity(s, context.Background(), epoch.Add(time.Second)), "process_consumed", false)
		if phase == 0 {
			checkFailure(t, waitExit(s, context.Background(), epoch.Add(time.Second)), "process_identity", false)
			return present(birth), nil
		}
		checkFailure(t, waitExit(s, context.Background(), epoch.Add(time.Second)), "process_consumed", false)
		return present(birth), nil
	})
	s = service(t, p, c)
	c.onNow = func() {
		checkFailure(t, confirmIdentity(s, context.Background(), epoch.Add(time.Second)), "process_consumed", false)
	}
	if err := confirmIdentity(s, context.Background(), epoch.Add(time.Second)); err != nil {
		t.Fatal(err)
	}
	phase = 1
	c.onSleep = func(context.Context, time.Duration) error {
		checkFailure(t, waitExit(s, context.Background(), epoch.Add(time.Second)), "process_consumed", false)
		c.advance(time.Second)
		return nil
	}
	checkFailure(t, waitExit(s, context.Background(), epoch.Add(time.Second)), "process_running", false)
}

// The release updater's classification of a wait failure, row for row the
// former boot cases: unknown when nil or uncertain; a certain failure is a
// clean refusal with its own code.
func TestFailureClassifiesForTheUpdater(t *testing.T) {
	var none *wait.Failure
	for _, c := range []struct {
		name    string
		f       *wait.Failure
		unknown bool
		code    string
		ok      bool
	}{
		{"certain", &wait.Failure{Code: "process_identity"}, false, "process_identity", true},
		{"uncertain", &wait.Failure{Code: "process_unknown", Uncertain: true}, true, "", false},
		{"typed-nil", none, true, "", false},
	} {
		phase, code, ok := c.f.UpdaterRefusal()
		if c.f.UpdaterUnknown() != c.unknown || code != c.code || ok != c.ok || (ok && phase != "refused") || (!ok && phase != "") {
			t.Fatalf("%s: unknown %v refusal %q %q %v", c.name, c.f.UpdaterUnknown(), phase, code, ok)
		}
	}
}

// measureProbe scripts one observation and counts the joins of it.
type measureProbe struct {
	observation client.ProcessObservation
	observeErr  error
	joinErr     error
	observed    int
	joined      int
}

func (p *measureProbe) Absent() bool { return false }

func (p *measureProbe) Observe(context.Context, time.Time) (client.ProcessObservation, error) {
	p.observed++
	return p.observation, p.observeErr
}
func (p *measureProbe) Join() error { p.joined++; return p.joinErr }

// The measurement joins the original observation on EVERY path, and a join
// failure is never a clean identity. A clean observation refusal is the one
// launch_helper_identity refusal; everything else stays opaque and uncertain.
func TestWaitsMeasureJoinsTheObservationOnEveryPath(t *testing.T) {
	until := epoch.Add(time.Second)
	present := client.ProcessObservation{Presence: client.ProcessPresent, Start: "Mon Oct 19 12:00:00 2026"}
	for _, tc := range []struct {
		name    string
		probe   measureProbe
		ok      bool
		refusal bool // a clean launch_helper_identity refusal
	}{
		{"present", measureProbe{observation: present}, true, false},
		{"absent", measureProbe{observation: client.ProcessObservation{Presence: client.ProcessAbsent}}, false, true},
		{"observation failed", measureProbe{observeErr: &release.ProcessProbeFailure{Kind: release.ProcessProbeStartFailure}}, false, false},
		{"join failed after a good observation", measureProbe{observation: present, joinErr: &release.ProcessProbeFailure{Kind: release.ProcessProbeCleanupUnknown}}, false, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			probe := tc.probe
			self, err := wait.Waits{}.Measure(context.Background(), until, 4321, &probe, &clock{now: epoch})
			if probe.joined != 1 {
				t.Fatalf("the original observation was joined %d times", probe.joined)
			}
			if tc.ok {
				if err != nil || self != (release.HelperSelfIdentity{PID: 4321, ProcessStart: "Mon Oct 19 12:00:00 2026"}) {
					t.Fatal("identity", self, err)
				}
				return
			}
			if err == nil || self != (release.HelperSelfIdentity{}) {
				t.Fatal("an unqualified measurement produced an identity", self, err)
			}
			var refusal *release.HelperRecoveryFailure
			if got := errors.As(err, &refusal) && refusal.Code == "launch_helper_identity" && !refusal.Uncertain && !refusal.Internal; got != tc.refusal {
				t.Fatalf("classification: clean launch_helper_identity refusal = %v, want %v (%v)", got, tc.refusal, err)
			}
			if !tc.refusal {
				var failure *updaterdomain.Failure
				if !errors.As(err, &failure) || !failure.Uncertain() {
					t.Fatalf("an unqualified measurement is not an uncertain updater failure: %#v", err)
				}
			}
		})
	}
}

func TestWaitsNewNeverReturnsATypedNilWaiter(t *testing.T) {
	probe := probeFunc(func(context.Context, time.Time) (client.ProcessObservation, error) {
		return client.ProcessObservation{}, nil
	})
	waiter, err := wait.Waits{}.New(birth, probe, &clock{now: epoch})
	if err != nil || waiter == nil {
		t.Fatal(waiter, err)
	}
	waiter, err = wait.Waits{}.New(" bad", probe, &clock{now: epoch})
	var f *wait.Failure
	if waiter != nil || !errors.As(err, &f) || f.Code != "process_input" {
		t.Fatalf("invalid token: %v %v", waiter, err)
	}
}

// The updater reaches the wait only through capability.ProcessWaiter: the absolute
// bound reaches the probe unchanged and both one-shot attempts stay consumed.
func TestWaitsWaiterKeepsTheBoundAndTheOneShotAttempts(t *testing.T) {
	var bounds []time.Time
	probe := probeFunc(func(_ context.Context, until time.Time) (client.ProcessObservation, error) {
		bounds = append(bounds, until)
		if len(bounds) == 1 {
			return present(birth), nil
		}
		return absent(), nil
	})
	waiter, err := wait.Waits{}.New(birth, probe, &clock{now: epoch})
	if err != nil {
		t.Fatal(err)
	}
	ctx := context.Background()
	checkFailure(t, waiter.WaitExit(ctx, epoch.Add(time.Second)), "process_identity", false)
	if err := waiter.ConfirmIdentity(ctx, epoch.Add(2*time.Second)); err != nil {
		t.Fatal(err)
	}
	checkFailure(t, waiter.ConfirmIdentity(ctx, epoch.Add(time.Second)), "process_consumed", false)
	if err := waiter.WaitExit(ctx, epoch.Add(3*time.Second)); err != nil {
		t.Fatal(err)
	}
	checkFailure(t, waiter.WaitExit(ctx, epoch.Add(time.Second)), "process_consumed", false)
	if len(bounds) != 2 || !bounds[0].Equal(epoch.Add(2*time.Second)) || !bounds[1].Equal(epoch.Add(3*time.Second)) {
		t.Fatalf("probe bounds %v", bounds)
	}
}

func confirmIdentity(s *wait.Service, ctx context.Context, until time.Time) error {
	result, err := s.ConfirmIdentity(ctx, wait.ConfirmIdentityCommand{Until: until})
	if (result == nil) == (err == nil) {
		panic("confirmation result and error disagree")
	}
	return err
}

func waitExit(s *wait.Service, ctx context.Context, until time.Time) error {
	result, err := s.WaitExit(ctx, wait.WaitExitCommand{Until: until})
	if (result == nil) == (err == nil) {
		panic("wait result and error disagree")
	}
	return err
}

// selfCaused is its own cause: a walk that follows it never ends by itself.
type selfCaused struct{}

func (*selfCaused) Error() string   { return "self caused" }
func (c *selfCaused) Unwrap() error { return c }

type unwraps []error

func (unwraps) Error() string     { return "unwraps" }
func (u unwraps) Unwrap() []error { return u }

type wraps struct{ cause error }

func (wraps) Error() string   { return "wraps" }
func (w wraps) Unwrap() error { return w.cause }

// A probe failure is certain only when every branch is one; a cancellation
// anywhere keeps its own code.
func TestAJoinedProbeFailureNeverLosesUncertainty(t *testing.T) {
	probe := func(k release.ProcessProbeFailureKind) error { return &release.ProcessProbeFailure{Kind: k} }
	certain, input := probe(release.ProcessProbeUnknown), probe(release.ProcessProbeInput)
	cleanup, canceled := probe(release.ProcessProbeCleanupUnknown), probe(release.ProcessProbeCanceled)
	var typedNil *release.ProcessProbeFailure
	excessive := make([]error, 128)
	for i := range excessive {
		excessive[i] = certain
	}
	type row struct {
		name      string
		err       error
		code      string
		uncertain bool
	}
	rows := []row{
		{"wrapped", fmt.Errorf("w: %w", certain), "process_unknown", false},
		{"two certain", errors.Join(certain, input), "process_unknown", false},
		{"at the budget", errors.Join(excessive[:127]...), "process_unknown", false},
		{"excessive", errors.Join(excessive...), "process_unknown", true},
		{"cycle", &selfCaused{}, "process_unknown", true},
		{"a cycle beside certainty", errors.Join(certain, &selfCaused{}), "process_unknown", true},
		{"empty join", errors.Join(certain, unwraps{}), "process_unknown", true},
		{"nil child", unwraps{certain, nil}, "process_unknown", true},
		{"nil cause", errors.Join(certain, wraps{}), "process_unknown", true},
		{"canceled after a cleanup", errors.Join(cleanup, context.Canceled), "context_cancelled", true},
		{"canceled kind first", errors.Join(canceled, certain), "context_cancelled", true},
	}
	rows = append(rows,
		row{"canceled after certain", errors.Join(certain, canceled), "context_cancelled", true},
		row{"canceled after a cleanup kind", errors.Join(cleanup, canceled), "context_cancelled", true},
		row{"canceled before a cleanup kind", errors.Join(canceled, cleanup), "context_cancelled", true},
		row{"explicit unknown beside", errors.Join(certain, updaterdomain.Fail(nil, true, certain)), "process_unknown", true},
		row{"explicit unknown around", updaterdomain.Fail(nil, true, certain), "process_unknown", true},
		row{"explicit unknown wrapper", &release.HelperRecoveryFailure{Uncertain: true, Cause: certain}, "process_unknown", true},
		row{"typed nil failure after", errors.Join(certain, (*updaterdomain.Failure)(nil)), "process_unknown", true},
		row{"typed nil failure before", errors.Join((*updaterdomain.Failure)(nil), certain), "process_unknown", true})
	for name, sibling := range map[string]error{
		"cleanup": cleanup, "deadline": probe(release.ProcessProbeDeadline), "context deadline": context.DeadlineExceeded,
		"foreign": errors.New("private"), "malformed": probe(release.ProcessProbeFailureKind(99)), "typed nil": typedNil,
		"start": probe(release.ProcessProbeStartFailure),
	} {
		rows = append(rows,
			row{name + " after", errors.Join(certain, sibling), "process_unknown", true},
			row{name + " before", errors.Join(sibling, certain), "process_unknown", true})
	}
	for _, r := range rows {
		t.Run(r.name, func(t *testing.T) {
			p := probeFunc(func(context.Context, time.Time) (client.ProcessObservation, error) {
				return client.ProcessObservation{}, r.err
			})
			done := make(chan error, 1)
			go func() {
				_, err := wait.Capture(context.Background(), epoch.Add(time.Second), p, &clock{now: epoch})
				done <- err
			}()
			select {
			case err := <-done:
				checkFailure(t, err, r.code, r.uncertain)
			case <-time.After(10 * time.Second):
				t.Fatal("the failure walk did not end")
			}
		})
	}
}

// The measurement must not turn an explicitly unknown probe error into a clean
// launch identity refusal.
func TestMeasureKeepsAnExplicitUnknownUncertain(t *testing.T) {
	certain := &release.ProcessProbeFailure{Kind: release.ProcessProbeUnknown}
	for name, probeErr := range map[string]error{
		"beside": errors.Join(certain, updaterdomain.Fail(nil, true, certain)),
		"around": updaterdomain.Fail(nil, true, certain),
	} {
		probe := &measureProbe{observeErr: probeErr}
		_, err := wait.Waits{}.Measure(context.Background(), epoch.Add(time.Second), 7, probe, &clock{now: epoch})
		var refusal *release.HelperRecoveryFailure
		var f *updaterdomain.Failure
		if errors.As(err, &refusal) && refusal.Code == "launch_helper_identity" || !errors.As(err, &f) || !f.Uncertain() {
			t.Fatalf("%s: %#v", name, err)
		}
	}
}

// After an unknown wait the kernel's "no such process" is still askable: until
// the bound, at least once, and only for a confirmed process.
func TestAwaitAbsenceAsksTheKernelUntilTheBound(t *testing.T) {
	alive := probeFunc(func(context.Context, time.Time) (client.ProcessObservation, error) { return present(birth), nil })
	for _, c := range []struct {
		name       string
		from, asks int
		bound      time.Duration
		gone       bool
	}{
		{"gone on the third ask", 3, 3, time.Second, true},
		{"still there at the bound", 100, 4, 250 * time.Millisecond, false},
		{"bound already passed, gone", 1, 1, 0, true},
		{"bound already passed, there", 2, 1, 0, false},
	} {
		t.Run(c.name, func(t *testing.T) {
			p, clk := &absentAfter{probeFunc: alive, from: c.from}, &clock{now: epoch}
			s := service(t, p, clk)
			ctx := context.Background()
			_, err := s.AwaitAbsence(ctx, wait.AwaitAbsenceCommand{Until: epoch.Add(c.bound)})
			checkFailure(t, err, "process_identity", false)
			if p.asks != 0 {
				t.Fatal("an unconfirmed process was asked about")
			}
			if err := confirmIdentity(s, ctx, epoch.Add(time.Second)); err != nil {
				t.Fatal(err)
			}
			result, err := s.AwaitAbsence(ctx, wait.AwaitAbsenceCommand{Until: epoch.Add(c.bound)})
			if c.gone && (err != nil || result == nil) {
				t.Fatal(err)
			}
			if !c.gone {
				checkFailure(t, err, "process_running", false)
			}
			if p.asks != c.asks {
				t.Fatal("asks", p.asks)
			}
		})
	}
}
