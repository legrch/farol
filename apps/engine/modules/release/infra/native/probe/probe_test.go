package probe

import (
	"context"
	"errors"
	"github.com/legrch/farol/apps/engine/modules/release/app/ports/client"
	"github.com/legrch/farol/apps/engine/modules/release/app/services/wait"
	release "github.com/legrch/farol/apps/engine/modules/release/domain"
	"io"
	"math"
	"os"
	"runtime"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

const birth = "Thu Oct 15 12:34:56 2026"

type fixtureBoundary struct {
	build     func(io.Writer, io.Writer) child
	existence func(int) bool
	prepares  atomic.Int32
	exists    atomic.Int32
	boundPID  atomic.Int64
}

func (b *fixtureBoundary) prepare(pid int, out, err io.Writer) child {
	b.prepares.Add(1)
	b.boundPID.Store(int64(pid))
	return b.build(out, err)
}
func (b *fixtureBoundary) absent(pid int) bool {
	b.exists.Add(1)
	if b.existence == nil {
		return false
	}
	return b.existence(pid)
}

type fixtureChild struct {
	startFn              func() error
	waitFn               func() (status, error)
	killFn               func() error
	starts, waits, kills atomic.Int32
}

func (c *fixtureChild) start() error {
	c.starts.Add(1)
	if c.startFn != nil {
		return c.startFn()
	}
	return nil
}
func (c *fixtureChild) wait() (status, error) {
	c.waits.Add(1)
	return c.waitFn()
}
func (c *fixtureChild) kill() error {
	c.kills.Add(1)
	if c.killFn != nil {
		return c.killFn()
	}
	return nil
}

func copyOutput(out io.Writer, text string) {
	// Exercise the independent ReaderFrom/EOF witness rather than just Write.
	_, _ = io.Copy(out, struct{ io.Reader }{strings.NewReader(text)})
}

func completeFixture(stdout, stderr string, code int, absent bool) (*Probe, *fixtureBoundary, *fixtureChild) {
	c := &fixtureChild{}
	b := &fixtureBoundary{existence: func(int) bool { return absent }}
	b.build = func(out, err io.Writer) child {
		c.waitFn = func() (status, error) {
			copyOutput(out, stdout)
			copyOutput(err, stderr)
			return status{exited: true, code: code}, nil
		}
		return c
	}
	return newProbe(23456, b), b, c
}

func requireKind(t *testing.T, err error, want release.ProcessProbeFailureKind) {
	t.Helper()
	var f *release.ProcessProbeFailure
	if !errors.As(err, &f) || f.Kind != want {
		t.Fatalf("failure = %v (%#v), want kind %d", err, f, want)
	}
	if err.Error() != "release_process_observation_failed" {
		t.Fatal("native detail leaked")
	}
}

func TestConstructorAndClosedInputs(t *testing.T) {
	for _, pid := range []int{-1, 0, 1} {
		_, err := New(pid)
		requireKind(t, err, release.ProcessProbeInput)
	}
	if int64(int(math.MaxInt32))+1 <= int64(math.MaxInt) {
		_, err := New(int(int64(math.MaxInt32) + 1))
		requireKind(t, err, release.ProcessProbeInput)
	}
	if runtime.GOOS != "darwin" {
		_, err := New(23456)
		requireKind(t, err, release.ProcessProbeUnknown)
	}
	var nilProbe *Probe
	if nilProbe.PID() != 0 {
		t.Fatal("nil PID")
	}
	for _, p := range []*Probe{nil, {}} {
		_, err := p.Observe(context.Background(), time.Now().Add(time.Second))
		requireKind(t, err, release.ProcessProbeInput)
	}
	p, b, _ := completeFixture(birth, "", 0, false)
	if p.PID() != 23456 {
		t.Fatal("PID changed")
	}
	_, err := p.Observe(nil, time.Now().Add(time.Second))
	requireKind(t, err, release.ProcessProbeInput)
	_, err = p.Observe(context.Background(), time.Time{})
	requireKind(t, err, release.ProcessProbeInput)
	_, err = p.Observe(context.Background(), time.Now().Add(-time.Second))
	requireKind(t, err, release.ProcessProbeDeadline)
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	_, err = p.Observe(ctx, time.Now().Add(time.Second))
	requireKind(t, err, release.ProcessProbeCanceled)
	if b.prepares.Load() != 0 {
		t.Fatal("preflight performed IO")
	}
}

func TestCompletedObservations(t *testing.T) {
	tests := []struct {
		name, stdout, stderr string
		code                 int
		absent               bool
		presence             client.ProcessPresence
		start                string
		exists               int32
	}{
		{"present0", "  " + birth + "\n", "", 0, false, client.ProcessPresent, birth, 0},
		{"present1", birth, "", 1, false, client.ProcessPresent, birth, 0},
		{"absent0", "", "", 0, true, client.ProcessAbsent, "", 1},
		{"absent1", "", "", 1, true, client.ProcessAbsent, "", 1},
		{"trimEmpty", "\x1c\t \n\u0085", "", 1, true, client.ProcessAbsent, "", 1},
		{"stillExists", "", "", 1, false, client.ProcessUnknown, "", 1},
		{"stderrWhitespace", birth, "\n", 0, false, client.ProcessUnknown, "", 0},
		{"exit2", "", "", 2, true, client.ProcessUnknown, "", 0},
		{"signal", "", "", -1, true, client.ProcessUnknown, "", 0},
		{"multiline", birth + "\nother", "", 0, true, client.ProcessUnknown, "", 0},
		{"control", "a\x00b", "", 0, true, client.ProcessUnknown, "", 0},
		{"invalidUTF8", "\xff", "", 0, true, client.ProcessUnknown, "", 0},
		{"unicodeLine", "a\u2028b", "", 0, true, client.ProcessUnknown, "", 0},
		{"longBirth", strings.Repeat("a", 129), "", 0, true, client.ProcessUnknown, "", 0},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			p, b, c := completeFixture(tt.stdout, tt.stderr, tt.code, tt.absent)
			got, err := p.Observe(context.Background(), time.Now().Add(time.Second))
			if tt.presence == client.ProcessUnknown {
				requireKind(t, err, release.ProcessProbeUnknown)
			} else if err != nil {
				t.Fatal(err)
			}
			if got.Presence != tt.presence || got.Start != tt.start || b.exists.Load() != tt.exists || b.boundPID.Load() != 23456 {
				t.Fatalf("observation = %#v, exists=%d bound=%d", got, b.exists.Load(), b.boundPID.Load())
			}
			if c.starts.Load() != 1 || c.waits.Load() != 1 || c.kills.Load() != 0 {
				t.Fatal("unexpected child lifecycle")
			}
			if err != nil {
				_, again := p.Observe(context.Background(), time.Now().Add(time.Second))
				requireKind(t, again, release.ProcessProbeUnknown)
				if c.starts.Load() != 1 {
					t.Fatal("tainted probe retried")
				}
			}
		})
	}
}

func TestMissingActualEOFRefusesEvenWithExitStatus(t *testing.T) {
	for _, missing := range []string{"stdout", "stderr", "both"} {
		t.Run(missing, func(t *testing.T) {
			b := &fixtureBoundary{build: func(out, err io.Writer) child {
				return &fixtureChild{waitFn: func() (status, error) {
					if missing == "stdout" || missing == "both" {
						_, _ = out.Write([]byte(birth)) // a prefix is not EOF
					} else {
						copyOutput(out, birth)
					}
					if missing != "stderr" && missing != "both" {
						copyOutput(err, "")
					}
					return status{exited: true, code: 1}, nil
				}}
			}}
			_, err := newProbe(23456, b).Observe(context.Background(), time.Now().Add(time.Second))
			requireKind(t, err, release.ProcessProbeCleanupUnknown)
			if b.exists.Load() != 0 {
				t.Fatal("missing EOF established absence")
			}
		})
	}
}

func TestStartFailureDoesNotWaitOrRetry(t *testing.T) {
	c := &fixtureChild{startFn: func() error { return errors.New("private native detail") }}
	b := &fixtureBoundary{build: func(io.Writer, io.Writer) child { return c }}
	p := newProbe(23456, b)
	_, err := p.Observe(context.Background(), time.Now().Add(time.Second))
	requireKind(t, err, release.ProcessProbeStartFailure)
	_, err = p.Observe(context.Background(), time.Now().Add(time.Second))
	requireKind(t, err, release.ProcessProbeStartFailure)
	if c.starts.Load() != 1 || c.waits.Load() != 0 || c.kills.Load() != 0 {
		t.Fatal("retried failed Start")
	}
}

func TestUnexpectedWaitErrorRetainsUncertainty(t *testing.T) {
	b := &fixtureBoundary{build: func(out, err io.Writer) child {
		return &fixtureChild{waitFn: func() (status, error) {
			copyOutput(out, birth)
			copyOutput(err, "")
			return status{exited: true, code: 0}, errors.New("unexpected native wait failure")
		}}
	}}
	p := newProbe(23456, b)
	_, err := p.Observe(context.Background(), time.Now().Add(time.Second))
	requireKind(t, err, release.ProcessProbeCleanupUnknown)
	_, err = p.Observe(context.Background(), time.Now().Add(time.Second))
	requireKind(t, err, release.ProcessProbeCleanupUnknown)
	if b.prepares.Load() != 1 {
		t.Fatal("unknown Wait retried")
	}
	if p.retained == nil {
		t.Fatal("uncertain owner discarded")
	}
}

func TestWaitWithoutTerminalProofStopsAndRetainsOriginalOwner(t *testing.T) {
	c := &fixtureChild{}
	b := &fixtureBoundary{build: func(out, err io.Writer) child {
		c.waitFn = func() (status, error) {
			copyOutput(out, birth)
			copyOutput(err, "")
			return status{}, errors.New("no terminal state")
		}
		return c
	}}
	p := newProbe(23456, b)
	_, err := p.Observe(context.Background(), time.Now().Add(time.Second))
	requireKind(t, err, release.ProcessProbeCleanupUnknown)
	if p.retained == nil || c.kills.Load() != 1 || c.waits.Load() != 1 || b.exists.Load() != 0 {
		t.Fatal("unknown native Wait lost ownership or retried")
	}
	_, err = p.Observe(context.Background(), time.Now().Add(time.Second))
	requireKind(t, err, release.ProcessProbeCleanupUnknown)
	if c.kills.Load() != 1 || c.waits.Load() != 1 {
		t.Fatal("uncertain cleanup retried")
	}
}

func TestSuccessfulSnapshotsMayObserveAgain(t *testing.T) {
	p, b, _ := completeFixture(birth, "", 0, false)
	until := time.Now().Add(time.Second)
	for range 2 {
		got, err := p.Observe(context.Background(), until)
		if err != nil || got.Presence != client.ProcessPresent || got.Start != birth {
			t.Fatalf("clean snapshot: %#v %v", got, err)
		}
	}
	if b.prepares.Load() != 2 {
		t.Fatal("clean observer was consumed")
	}
}

func TestTokenBoundAndExactTrim(t *testing.T) {
	for _, tc := range []struct {
		raw, want string
		ok        bool
	}{
		{"", "", true}, {" \n\t\x1c\x1f\u0085\u3000", "", true},
		{" \t\n" + birth + "\n\u00a0", birth, true},
		{strings.Repeat("é", 64), strings.Repeat("é", 64), true},
		{strings.Repeat("é", 65), "", false},
		{"a\tb", "", false}, {"a\rb", "", false}, {"a\x7fb", "", false},
		{"a\u2029b", "", false}, {"\xff ", "", false},
	} {
		got, ok := startToken([]byte(tc.raw))
		if ok != tc.ok || got != tc.want {
			t.Fatalf("token %q => %q,%v", tc.raw, got, ok)
		}
	}
}

// These fixtures retain the real native lifecycle and the owning app policy.
// Controlled child primitives are not Darwin, helper, package or installed proof.
type compositionClock struct {
	origin  time.Time
	elapsed atomic.Int64
}

func (c *compositionClock) Now() time.Time { return c.origin.Add(time.Duration(c.elapsed.Load())) }
func (c *compositionClock) Sleep(ctx context.Context, d time.Duration) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	c.elapsed.Add(int64(d))
	return nil
}

type compositionStep struct {
	stdout, stderr                    string
	startFailure, missingEOF, timeout bool
	after                             func()
}

func composedProbe(t *testing.T, steps []compositionStep) (*Probe, *fixtureBoundary, []*fixtureChild) {
	t.Helper()
	children := make([]*fixtureChild, len(steps))
	for i := range children {
		children[i] = &fixtureChild{}
	}
	b := &fixtureBoundary{existence: func(int) bool { return true }}
	b.build = func(out, diagnostic io.Writer) child {
		index := int(b.prepares.Load()) - 1
		if index >= len(steps) {
			t.Error("composition launched an extra observation")
			return nil
		}
		step, c := steps[index], children[index]
		if step.startFailure {
			c.startFn = func() error { return errors.New("controlled startup failure") }
		}
		killed := make(chan struct{})
		c.killFn = func() error { close(killed); return nil }
		c.waitFn = func() (status, error) {
			if step.timeout {
				<-killed
			}
			if step.missingEOF {
				_, _ = out.Write([]byte(step.stdout))
			} else {
				copyOutput(out, step.stdout)
			}
			copyOutput(diagnostic, step.stderr)
			if step.after != nil {
				step.after()
			}
			return status{exited: true, code: 0}, nil
		}
		return c
	}
	return newProbe(23456, b), b, children
}

func composedService(t *testing.T, p *Probe, clock *compositionClock) *wait.Service {
	t.Helper()
	s, err := wait.New(birth, p, clock)
	if err != nil {
		t.Fatal(err)
	}
	return s
}

func requireAppFailure(t *testing.T, err error, code string, uncertain bool) {
	t.Helper()
	var f *wait.Failure
	if !errors.As(err, &f) || f == nil || f.Code != code || f.Uncertain != uncertain {
		t.Fatalf("app failure = %#v (%v), want %s uncertain=%t", f, err, code, uncertain)
	}
}

func TestCompositionPreservesNativeFailureClassification(t *testing.T) {
	for _, method := range []string{"capture", "confirm", "wait"} {
		for _, tc := range []struct {
			name      string
			step      compositionStep
			uncertain bool
		}{
			{"completed-refusal", compositionStep{stdout: birth, stderr: "\n"}, false},
			{"startup", compositionStep{startFailure: true}, true},
			{"cleanup-without-eof", compositionStep{stdout: birth, missingEOF: true}, true},
			{"in-flight-deadline", compositionStep{timeout: true}, true},
		} {
			t.Run(method+"/"+tc.name, func(t *testing.T) {
				clock := &compositionClock{origin: time.Now()}
				until := clock.Now().Add(2 * time.Second)
				if tc.step.timeout {
					// Hold the app clock before the deadline so the native typed
					// timeout reaches app error mapping, independent of scheduler
					// timing between a matching poll and app budget expiry.
					until = clock.Now().Add(80 * time.Millisecond)
				}
				steps := []compositionStep{tc.step}
				if method == "wait" {
					steps = append([]compositionStep{{stdout: birth}}, steps...)
				}
				p, b, children := composedProbe(t, steps)
				var err error
				switch method {
				case "capture":
					var token string
					token, err = wait.Capture(context.Background(), until, p, clock)
					if token != "" {
						t.Fatal("failed capture disclosed an identity")
					}
				case "confirm":
					s := composedService(t, p, clock)
					err = confirmIdentity(s, context.Background(), until)
					requireAppFailure(t, waitExit(s, context.Background(), until), "process_identity", false)
					requireAppFailure(t, confirmIdentity(s, context.Background(), until), "process_consumed", false)
				case "wait":
					s := composedService(t, p, clock)
					if e := confirmIdentity(s, context.Background(), until); e != nil {
						t.Fatal(e)
					}
					err = waitExit(s, context.Background(), until)
					requireAppFailure(t, waitExit(s, context.Background(), until), "process_consumed", false)
				}
				requireAppFailure(t, err, "process_unknown", tc.uncertain)
				// A fresh app operation still cannot relaunch a tainted native probe.
				_, again := wait.Capture(context.Background(), time.Now().Add(time.Second), p, clock)
				requireAppFailure(t, again, "process_unknown", tc.uncertain)
				if b.prepares.Load() != int32(len(steps)) || b.exists.Load() != 0 {
					t.Fatal("failed observation retried or established absence")
				}
				for i, c := range children {
					wantWait, wantKill := int32(1), int32(0)
					if steps[i].startFailure {
						wantWait = 0
					}
					if steps[i].timeout {
						wantKill = 1
					}
					if c.starts.Load() != 1 || c.waits.Load() != wantWait || c.kills.Load() != wantKill {
						t.Fatalf("child %d lifecycle: start=%d wait=%d kill=%d", i, c.starts.Load(), c.waits.Load(), c.kills.Load())
					}
				}
			})
		}
	}
}

func TestCompositionIdentityWitnessAndOnceState(t *testing.T) {
	clock := &compositionClock{origin: time.Now()}
	until := clock.Now().Add(2 * time.Second)
	p, b, children := composedProbe(t, []compositionStep{{stdout: "  " + birth + "\n"}, {stdout: birth}, {}})
	token, err := wait.Capture(context.Background(), until, p, clock)
	if err != nil || token != birth {
		t.Fatalf("capture did not preserve native trimmed token: %q %v", token, err)
	}
	s := composedService(t, p, clock)
	requireAppFailure(t, waitExit(s, context.Background(), until), "process_identity", false)
	if err = confirmIdentity(s, context.Background(), until); err != nil {
		t.Fatal(err)
	}
	copy := *s
	requireAppFailure(t, confirmIdentity(&copy, context.Background(), until), "process_consumed", false)
	if err = waitExit(&copy, context.Background(), until); err != nil {
		t.Fatal(err)
	}
	requireAppFailure(t, waitExit(s, context.Background(), until), "process_consumed", false)
	if b.prepares.Load() != 3 || b.exists.Load() != 1 {
		t.Fatal("witness/copy duplicated an observation or absence lacked native proof")
	}
	for _, c := range children {
		if c.starts.Load() != 1 || c.waits.Load() != 1 || c.kills.Load() != 0 {
			t.Fatal("clean composition changed child lifecycle")
		}
	}
}

func TestCompositionReuseAndLateAbsenceRefuse(t *testing.T) {
	for _, scenario := range []string{"initial-reuse", "reuse-after-confirm", "late-absence"} {
		t.Run(scenario, func(t *testing.T) {
			clock := &compositionClock{origin: time.Now()}
			until := clock.Now().Add(time.Second)
			steps := []compositionStep{{stdout: birth}, {stdout: "different birth"}}
			code, uncertain := "process_reused", false
			if scenario == "initial-reuse" {
				steps = steps[1:]
				code = "process_identity"
			}
			if scenario == "late-absence" {
				// The native child finishes in budget, but its absence is late
				// at the app boundary. Neither successful EOF nor ESRCH can
				// override the original method budget.
				steps[1] = compositionStep{after: func() { clock.elapsed.Store(int64(time.Second)) }}
				code, uncertain = "process_unknown", true
			}
			p, b, children := composedProbe(t, steps)
			s := composedService(t, p, clock)
			err := confirmIdentity(s, context.Background(), until)
			if scenario != "initial-reuse" {
				if err != nil {
					t.Fatal(err)
				}
				err = waitExit(s, context.Background(), until)
			}
			requireAppFailure(t, err, code, uncertain)
			if b.prepares.Load() != int32(len(steps)) {
				t.Fatal("unexpected native retry")
			}
			if scenario == "late-absence" && b.exists.Load() != 1 {
				t.Fatal("absence fixture lacked native proof")
			}
			for _, c := range children {
				if c.kills.Load() != 0 {
					t.Fatal("identity refusal signaled child")
				}
			}
		})
	}
}

func TestCompositionActualFixedPSCaptureAndConfirm(t *testing.T) {
	if runtime.GOOS != "linux" && runtime.GOOS != "darwin" {
		t.Skip("fixed ps mechanism unavailable")
	}
	// Only the original fixed ps child runs. The observed target is this test
	// process; no nonzero target signal or production constructor is used.
	p := newProbe(os.Getpid(), nativeBoundary{})
	clock := &compositionClock{origin: time.Now()}
	token, err := wait.Capture(context.Background(), time.Now().Add(2*time.Second), p, clock)
	if err != nil || token == "" {
		t.Fatalf("actual capture: %q %v", token, err)
	}
	s, err := wait.New(token, p, clock)
	if err != nil {
		t.Fatal(err)
	}
	if err = confirmIdentity(s, context.Background(), time.Now().Add(2*time.Second)); err != nil {
		t.Fatal(err)
	}
	if runtime.GOOS == "linux" {
		if _, err = New(os.Getpid()); err == nil {
			t.Fatal("portable fixture enabled production Linux route")
		}
	}
	t.Logf("actual %s fixed ps through app Capture/Confirm only; Darwin parity and updater selection unqualified", runtime.GOOS)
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

// Absence is its own primitive: a failed ps observation does not silence it.
func TestAbsentAnswersAfterAFailedObservation(t *testing.T) {
	p, b, _ := completeFixture("", "denied", 2, false)
	if _, err := p.Observe(context.Background(), time.Now().Add(time.Second)); err == nil {
		t.Fatal("the observation did not fail")
	}
	if p.Absent() {
		t.Fatal("a present process read as absent")
	}
	b.existence = func(int) bool { return true }
	if !p.Absent() || b.prepares.Load() != 1 {
		t.Fatal("absence was not answered, or ps was launched again")
	}
}
