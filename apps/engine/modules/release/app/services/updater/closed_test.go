package updater

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/legrch/farol/apps/engine/modules/release/app/ports/capability"
	"github.com/legrch/farol/apps/engine/modules/release/app/ports/client"
	executionapp "github.com/legrch/farol/apps/engine/modules/release/app/services/execution"
	release "github.com/legrch/farol/apps/engine/modules/release/domain"
	updaterdomain "github.com/legrch/farol/apps/engine/modules/release/domain/updater"
	"github.com/legrch/farol/apps/engine/modules/release/infra/native/handoff"
)

// All native owners here are PRIVATE SYMBOLIC seams. The real parser and codecs
// exercise correlation; these tests prove neither descriptors nor Darwin custody.
type closedHelperFixture struct {
	events                                               []string
	input, continuation                                  []byte
	frames                                               [][]byte
	inputErr, emitErr, continueErr, acquireErr           error
	inputClose, channelClose, routeClose, admissionClose error
	checkErr                                             error
	failCheck, checks, callback, acquired                int
	beforeRead, afterEmit, beforeCheck                   func()
	beforeContinue                                       func()
	beforeClose                                          func()
	// Routes seam: an error WithFiles returns WITHOUT invoking the callback.
	routesPreErr error
	beforeRoutes func()
	until        time.Time
	captured     release.HelperRequest
	slot         []byte
	routesFiles  client.UpdaterFiles
	// Readiness seam: configured outcome plus what the seam observed.
	readyErr, readyCause                   error
	readyPanic                             any
	readyResult                            capability.UpdaterReadiness
	beforeReady                            func(context.Context)
	readyCtx                               context.Context
	readyHelper                            helper
	readyCalls, framesAtReady, readyChecks int
	readyMilestone                         capability.UpdaterMilestone
	// Execution seam: what the symbolic executor was handed and its outcome.
	execCalls int
	execFn    func(context.Context, execution) (*capability.UpdaterResult, error)
}

func closedHelperJSON(t *testing.T, v any) []byte {
	t.Helper()
	b, e := json.Marshal(v)
	if e != nil {
		t.Fatal(e)
	}
	return b
}
func closedHelperRequestFixture() map[string]any {
	return map[string]any{
		"schema": "farol.installed-update/1", "action": "apply", "home": "/disposable-fixture-home", "operationId": strings.Repeat("1", 32),
		"source": map[string]any{"digest": strings.Repeat("2", 64), "version": "source-version", "buildId": strings.Repeat("3", 64)},
		"target": map[string]any{"digest": strings.Repeat("4", 64), "version": "target-version", "buildId": strings.Repeat("5", 64)},
		"drain":  map[string]any{"status": "reconciled", "acceptedSource": strings.Repeat("3", 64), "acceptedTarget": strings.Repeat("5", 64)},
		"pid":    1234, "processStart": "opaque predecessor birth", "waitSeconds": 30, "relaunch": false, "installLocation": "legacy",
		"predecessor":   map[string]any{"kind": "confirmed_closed", "startedAt": "2026-10-16T12:00:00Z", "lastQuitSha256": strings.Repeat("6", 64), "stateIdentity": map[string]any{"device": "11", "inode": "12"}},
		"leaseIdentity": map[string]any{"device": "11", "inode": "13"},
	}
}
func closedHelperContinuation(r map[string]any) map[string]any {
	m := map[string]any{"schema": "farol.installed-update-continue/1"}
	for _, k := range []string{"operationId", "action", "source", "target", "pid", "processStart", "predecessor", "leaseIdentity"} {
		m[k] = r[k]
	}
	return m
}
func newClosedHelperFixture(t *testing.T) *closedHelperFixture {
	t.Helper()
	r := closedHelperRequestFixture()
	return &closedHelperFixture{input: closedHelperJSON(t, r), continuation: closedHelperJSON(t, closedHelperContinuation(r)), until: time.Now().Add(10 * time.Second), routesFiles: &recordFiles{}}
}
func (f *closedHelperFixture) event(s string) { f.events = append(f.events, s) }

type closedHelperFixtureInput struct{ f *closedHelperFixture }

func (r closedHelperFixtureInput) Read(ctx context.Context, u time.Time) ([]byte, error) {
	r.f.event("read")
	r.f.until = u
	if r.f.beforeRead != nil {
		r.f.beforeRead()
	}
	return append([]byte(nil), r.f.input...), r.f.inputErr
}
func (r closedHelperFixtureInput) Close() error { r.f.event("input-close"); return r.f.inputClose }

type closedHelperFixtureChannels struct{ f *closedHelperFixture }

func (c closedHelperFixtureChannels) Emit(ctx context.Context, u time.Time, b []byte) error {
	c.f.event("emit")
	c.f.frames = append(c.f.frames, append([]byte(nil), b...))
	if c.f.afterEmit != nil {
		c.f.afterEmit()
	}
	return c.f.emitErr
}
func (c closedHelperFixtureChannels) AwaitContinue(ctx context.Context, u time.Time) ([]byte, error) {
	c.f.event("continue")
	if c.f.beforeContinue != nil {
		c.f.beforeContinue()
	}
	return append([]byte(nil), c.f.continuation...), c.f.continueErr
}
func (c closedHelperFixtureChannels) Close() error {
	c.f.event("channels-close")
	return c.f.channelClose
}

type closedHelperFixtureRoutes struct{ f *closedHelperFixture }

func (r closedHelperFixtureRoutes) WithFiles(ctx context.Context, fn func(client.UpdaterFiles) error) error {
	r.f.event("with-files")
	if r.f.beforeRoutes != nil {
		r.f.beforeRoutes()
	}
	if r.f.routesPreErr != nil {
		return r.f.routesPreErr
	}
	return fn(r.f.routesFiles)
}
func (r closedHelperFixtureRoutes) Close() error { r.f.event("routes-close"); return r.f.routeClose }

type closedHelperFixtureAdmission struct{ f *closedHelperFixture }

func (a closedHelperFixtureAdmission) Check(ctx context.Context) error {
	a.f.event("check")
	a.f.checks++
	if a.f.beforeCheck != nil {
		a.f.beforeCheck()
	}
	if a.f.failCheck == a.f.checks {
		return a.f.checkErr
	}
	return nil
}
func (a closedHelperFixtureAdmission) AcquireUpdate(context.Context) error {
	a.f.event("acquire")
	a.f.acquired++
	return a.f.acquireErr
}
func (a closedHelperFixtureAdmission) Close() error {
	a.f.event("admission-close")
	if a.f.beforeClose != nil {
		a.f.beforeClose()
	}
	return a.f.admissionClose
}
func (f *closedHelperFixture) ready(ctx context.Context, m capability.UpdaterMilestone, h helper) (capability.UpdaterReadiness, error) {
	f.event("ready")
	f.readyCalls++
	f.readyCtx, f.readyHelper, f.readyMilestone = ctx, h, m
	f.framesAtReady, f.readyChecks = len(f.frames), f.checks
	if f.beforeReady != nil {
		f.beforeReady(ctx)
	}
	if f.readyPanic != nil {
		panic(f.readyPanic)
	}
	if f.readyErr != nil {
		return nil, f.readyErr
	}
	if f.readyResult != nil {
		return f.readyResult, nil
	}
	return &executionapp.Readiness{}, nil
}
func (f *closedHelperFixture) deps() closedDependencies {
	return closedDependencies{
		ready: f.ready,
		execute: func(ctx context.Context, in execution) (*capability.UpdaterResult, error) {
			f.event("execute")
			f.execCalls++
			if f.execFn != nil {
				return f.execFn(ctx, in)
			}
			return &capability.UpdaterResult{Phase: "verified"}, nil
		},
		take: func() (client.UpdaterInput, client.UpdaterChannels, client.UpdaterLease, error) {
			f.event("take")
			return closedHelperFixtureInput{f}, closedHelperFixtureChannels{f}, fixtureLease{}, nil
		},
		borrow: func(_ client.UpdaterLease, fn func() error) error {
			f.event("borrow")
			defer f.event("borrow-return")
			return fn()
		},
		open: func(_ context.Context, r release.HelperRequest, u time.Time) (client.UpdaterRoutes, error) {
			f.event("open")
			f.captured = requestCopy(r)
			if !u.Equal(f.until) {
				panic("bound changed")
			}
			return closedHelperFixtureRoutes{f}, nil
		},
		admission: func(files client.UpdaterFiles, _ client.UpdaterLease, r release.HelperRequest, b []byte, u time.Time) (client.UpdaterAdmission, error) {
			f.event("admission")
			f.slot = append([]byte(nil), b...)
			if !reflect.DeepEqual(r, f.captured) || files != f.routesFiles || !u.Equal(f.until) {
				panic("binding changed")
			}
			return closedHelperFixtureAdmission{f}, nil
		},
		shared: testShared(),
	}
}
func (f *closedHelperFixture) run(ctx context.Context, fn func(helper) error) error {
	return withClosed(ctx, f.until, func(s helper) error {
		f.event("callback")
		f.callback++
		if fn != nil {
			return fn(s)
		}
		return nil
	}, f.deps())
}
func closedHelperHas(events []string, s string) bool {
	for _, v := range events {
		if v == s {
			return true
		}
	}
	return false
}
func closedHelperFailureCheck(t *testing.T, err error, causes ...error) {
	t.Helper()
	if err == nil {
		t.Fatal("accepted refused/unknown operation")
	}
	if err.Error() != "release_closed_helper_refused_or_unknown" {
		t.Fatalf("outer text escaped: %q", err)
	}
	for _, e := range causes {
		if !errors.Is(err, e) {
			t.Fatalf("lost cause %T", e)
		}
	}
}
func closedHelperClosedOnce(t *testing.T, f *closedHelperFixture) {
	t.Helper()
	for _, s := range []string{"input-close", "channels-close", "routes-close", "admission-close"} {
		n := 0
		for _, e := range f.events {
			if e == s {
				n++
			}
		}
		if n != 1 {
			t.Fatalf("%s count %d: %v", s, n, f.events)
		}
	}
}

func TestClosedHelperDeterministicOrderAndCorrelation(t *testing.T) {
	for _, action := range []string{"apply", "rollback"} {
		t.Run(action, func(t *testing.T) {
			f := newClosedHelperFixture(t)
			r := closedHelperRequestFixture()
			r["action"] = action
			f.input = closedHelperJSON(t, r)
			f.continuation = closedHelperJSON(t, closedHelperContinuation(r))
			if e := f.run(context.Background(), nil); e != nil {
				t.Fatal(e)
			}
			want := []string{"take", "read", "borrow", "open", "with-files", "admission", "check", "ready", "check", "emit", "check", "continue", "check", "acquire", "check", "callback", "check", "admission-close", "routes-close", "borrow-return", "channels-close", "input-close"}
			if !reflect.DeepEqual(f.events, want) {
				t.Fatalf("order:\n%v\n%v", f.events, want)
			}
			if len(f.frames) != 1 {
				t.Fatal("ACK attempt count")
			}
			var got map[string]any
			if json.Unmarshal(f.frames[0], &got) != nil {
				t.Fatal("ACK JSON")
			}
			ready := closedHelperContinuation(r)
			ready["schema"] = "farol.installed-update-handoff/1"
			ready["phase"] = "closed_predecessor_ready"
			var expected map[string]any
			_ = json.Unmarshal(closedHelperJSON(t, ready), &expected)
			if !reflect.DeepEqual(got, expected) {
				t.Fatal("ACK did not preserve every correlated value")
			}
			for _, s := range []string{"legacy", r["operationId"].(string), "source-version", "target-version", strings.Repeat("2", 64), strings.Repeat("3", 64), strings.Repeat("4", 64), strings.Repeat("5", 64)} {
				if !bytes.Contains(f.slot, []byte(s)) {
					t.Fatal("slot binding omitted value")
				}
			}
			closedHelperClosedOnce(t, f)
		})
	}
}
func TestClosedHelperDeterministicUnsupportedBeforeNative(t *testing.T) {
	for _, mode := range []string{"no-predecessor", "no-location", "recover", "malformed", "overflow", "partial"} {
		t.Run(mode, func(t *testing.T) {
			f := newClosedHelperFixture(t)
			r := closedHelperRequestFixture()
			switch mode {
			case "no-predecessor":
				delete(r, "predecessor")
				delete(r, "leaseIdentity")
			case "no-location":
				delete(r, "installLocation")
			case "recover":
				r["action"] = "recover"
			}
			f.input = closedHelperJSON(t, r)
			switch mode {
			case "malformed":
				f.input = []byte(`{"schema":null}`)
			case "overflow":
				f.input = bytes.Repeat([]byte("x"), 8193)
			case "partial":
				f.input = f.input[:len(f.input)-1]
			}
			closedHelperFailureCheck(t, f.run(context.Background(), nil))
			if closedHelperHas(f.events, "borrow") || f.callback != 0 || len(f.frames) != 0 {
				t.Fatal("unsupported request reached native custody")
			}
		})
	}
}
func TestClosedHelperDeterministicContinuationCorrelation(t *testing.T) {
	for _, path := range []string{"schema", "operationId", "action", "pid", "processStart", "source.digest", "source.version", "source.buildId", "target.digest", "target.version", "target.buildId", "predecessor.kind", "predecessor.startedAt", "predecessor.lastQuitSha256", "predecessor.stateIdentity.device", "predecessor.stateIdentity.inode", "leaseIdentity.device", "leaseIdentity.inode"} {
		t.Run(path, func(t *testing.T) {
			f := newClosedHelperFixture(t)
			m := closedHelperContinuation(closedHelperRequestFixture())
			parts := strings.Split(path, ".")
			target := m
			for _, part := range parts[:len(parts)-1] {
				target = target[part].(map[string]any)
			}
			key := parts[len(parts)-1]
			if key == "pid" {
				target[key] = 1235
			} else {
				target[key] = "changed"
			}
			f.continuation = closedHelperJSON(t, m)
			closedHelperFailureCheck(t, f.run(context.Background(), nil))
			if f.callback != 0 || f.acquired != 0 || len(f.frames) != 1 {
				t.Fatal("mismatch reached post-continuation authority")
			}
			closedHelperClosedOnce(t, f)
		})
	}
}
func TestClosedHelperDeterministicContinuationRefusals(t *testing.T) {
	for _, mode := range []string{"empty", "partial", "overflow", "duplicate", "trailing", "withheld-eof", "transport-error", "ACK-error"} {
		t.Run(mode, func(t *testing.T) {
			f := newClosedHelperFixture(t)
			cause := errors.New("private-native-cause")
			switch mode {
			case "empty":
				f.continuation = nil
			case "partial":
				f.continuation = f.continuation[:len(f.continuation)-1]
			case "overflow":
				f.continuation = bytes.Repeat([]byte("x"), 4097)
			case "duplicate":
				f.continuation = append([]byte(`{"schema":"duplicate",`), f.continuation[1:]...)
			case "trailing":
				f.continuation = append(f.continuation, []byte(`{}`)...)
			case "withheld-eof":
				f.continueErr = context.DeadlineExceeded // A seam, not physical EOF evidence.
			case "transport-error":
				f.continueErr = cause
			case "ACK-error":
				f.emitErr = cause
			}
			err := f.run(context.Background(), nil)
			closedHelperFailureCheck(t, err)
			if mode == "transport-error" || mode == "ACK-error" {
				closedHelperFailureCheck(t, err, cause)
			}
			if f.callback != 0 || f.acquired != 0 || len(f.frames) != 1 {
				t.Fatal("transport/invalid frame admitted callback or resent ACK")
			}
			closedHelperClosedOnce(t, f)
		})
	}
}
func TestClosedHelperDeterministicBoundaryRefusals(t *testing.T) {
	for _, cause := range []error{handoff.ErrPathReplaced, handoff.ErrStateChanged, handoff.ErrLeaseIdentity, handoff.ErrProcessRunning, handoff.ErrProcessUnknown, handoff.ErrQuitStale, handoff.ErrQuitNotConfirmed, errors.New("private-slot-replacement")} {
		for boundary := 1; boundary <= 6; boundary++ {
			f := newClosedHelperFixture(t)
			f.failCheck = boundary
			f.checkErr = cause
			err := f.run(context.Background(), nil)
			_, clean := cause.(handoff.Code)
			if boundary <= 2 && clean {
				// A provably clean custody refusal before the ACK sends the one refused frame.
				if refused, ok := err.(*refused); !ok || refused.code != string(cause.(handoff.Code)) || len(f.frames) != 1 || !bytes.Contains(f.frames[0], []byte(`"phase":"refused"`)) {
					t.Fatalf("boundary %d cause %v: %#v frames %q", boundary, cause, err, f.frames)
				}
			} else {
				closedHelperFailureCheck(t, err, cause)
				if boundary <= 2 && len(f.frames) != 0 {
					t.Fatal("unclassified pre-ACK failure exposed a frame")
				}
			}
			if boundary <= 5 && f.callback != 0 {
				t.Fatal("refusal reached callback")
			}
			if boundary <= 4 && f.acquired != 0 {
				t.Fatal("pre-continuation refusal acquired lock")
			}
			if boundary == 6 && f.callback != 1 {
				t.Fatal("post-callback boundary not exercised")
			}
			closedHelperClosedOnce(t, f)
		}
	}
}
func TestClosedHelperDeterministicCopiedRetainedScope(t *testing.T) {
	f := newClosedHelperFixture(t)
	var retained, copied helper
	var r release.HelperRequest
	if err := f.run(context.Background(), func(s helper) error {
		retained = s
		copied = s
		return copied.withFiles(context.Background(), func(_ context.Context, files client.UpdaterFiles, request release.HelperRequest, u time.Time) error {
			r = requestCopy(request)
			if files != f.routesFiles || !u.Equal(f.until) {
				t.Fatal("borrow/bound changed")
			}
			*request.LeaseIdentity = release.HelperIdentity{Device: "changed", Inode: "changed"}
			if !reflect.DeepEqual(r, s.state.request) {
				t.Fatal("callback mutated captured request")
			}
			return s.reverify(context.Background(), r)
		})
	}); err != nil {
		t.Fatal(err)
	}
	before := f.checks
	closedHelperFailureCheck(t, retained.reverify(context.Background(), r))
	closedHelperFailureCheck(t, copied.withFiles(context.Background(), func(context.Context, client.UpdaterFiles, release.HelperRequest, time.Time) error {
		t.Fatal("retained borrow ran")
		return nil
	}))
	if before != f.checks {
		t.Fatal("closed wrapper performed native work")
	}
	closedHelperClosedOnce(t, f)
}
func TestClosedHelperDeterministicOneShotAndUnknown(t *testing.T) {
	for _, mode := range []string{"copy-used", "changed-request", "retained-unknown", "nil-callback"} {
		t.Run(mode, func(t *testing.T) {
			f := newClosedHelperFixture(t)
			cause := errors.New("private-uncertainty")
			err := f.run(context.Background(), func(s helper) error {
				copy := s
				r := requestCopy(s.state.request)
				if mode == "copy-used" {
					if e := s.withFiles(context.Background(), func(context.Context, client.UpdaterFiles, release.HelperRequest, time.Time) error { return nil }); e != nil {
						return e
					}
					before := f.checks
					e := copy.withFiles(context.Background(), func(context.Context, client.UpdaterFiles, release.HelperRequest, time.Time) error {
						t.Fatal("second borrow")
						return nil
					})
					if f.checks != before {
						t.Fatal("duplicate borrow did I/O")
					}
					return e
				}
				if mode == "nil-callback" {
					return s.withFiles(context.Background(), nil)
				}
				if mode == "changed-request" {
					*r.InstallLocation = "shared"
					closedHelperFailureCheck(t, s.reverify(context.Background(), r))
					r = requestCopy(s.state.request)
				} else {
					s.retainUnknown(cause)
				}
				before := f.checks
				closedHelperFailureCheck(t, copy.reverify(context.Background(), r))
				if f.checks != before {
					t.Fatal("unknown owner did I/O")
				}
				return nil
			})
			closedHelperFailureCheck(t, err)
			if mode == "retained-unknown" {
				closedHelperFailureCheck(t, err, cause)
			}
			closedHelperClosedOnce(t, f)
		})
	}
}

type closedHelperLagContext struct {
	context.Context
	until time.Time
}

func (c closedHelperLagContext) Deadline() (time.Time, bool) { return c.until, true }
func TestClosedHelperDeterministicOriginalDeadlineAndCancellation(t *testing.T) {
	for _, mode := range []string{"elapsed-caller", "elapsed-original", "fresh-wrapper", "canceled-native"} {
		t.Run(mode, func(t *testing.T) {
			f := newClosedHelperFixture(t)
			deadline := time.Now().Add(15 * time.Millisecond)
			ctx := context.Context(context.Background())
			native := errors.New("private-native-late-result")
			if mode == "elapsed-caller" {
				ctx = closedHelperLagContext{ctx, deadline}
				f.beforeRead = func() { time.Sleep(time.Until(deadline) + time.Millisecond) }
			}
			if mode == "elapsed-original" {
				f.until = deadline
				f.beforeRead = func() { time.Sleep(time.Until(deadline) + time.Millisecond) }
			}
			if mode == "fresh-wrapper" {
				deadline = time.Now().Add(100 * time.Millisecond)
				f.until = deadline
			}
			var cancel context.CancelCauseFunc
			if mode == "canceled-native" {
				ctx, cancel = context.WithCancelCause(ctx)
				f.beforeCheck = func() { cancel(native) }
				f.failCheck = 1
				f.checkErr = native
			}
			err := f.run(ctx, func(s helper) error {
				if mode == "fresh-wrapper" {
					time.Sleep(time.Until(deadline) + time.Millisecond)
					return s.reverify(context.Background(), requestCopy(s.state.request))
				}
				t.Fatal("late request reached callback")
				return nil
			})
			closedHelperFailureCheck(t, err)
			if mode == "canceled-native" {
				closedHelperFailureCheck(t, err, native, context.Canceled)
			} else {
				closedHelperFailureCheck(t, err, context.DeadlineExceeded)
			}
			if mode == "fresh-wrapper" && f.callback != 1 {
				t.Fatal("fresh-context callback not exercised")
			}
			if mode != "fresh-wrapper" && len(f.frames) != 0 {
				t.Fatal("late request emitted ACK")
			}
		})
	}
}
func TestClosedHelperDeterministicCallbackJoinAndCleanupCauses(t *testing.T) {
	f := newClosedHelperFixture(t)
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	entered, unblock := make(chan struct{}), make(chan struct{})
	done := make(chan error, 1)
	callback := errors.New("private-callback")
	cleanup := []error{errors.New("private-input-close"), errors.New("private-channel-close"), errors.New("private-route-close"), errors.New("private-admission-close")}
	f.inputClose, f.channelClose, f.routeClose, f.admissionClose = cleanup[0], cleanup[1], cleanup[2], cleanup[3]
	go func() {
		done <- f.run(ctx, func(helper) error { close(entered); <-unblock; return callback })
	}()
	<-entered
	cancel()
	select {
	case <-done:
		t.Fatal("callback abandoned on cancellation")
	case <-time.After(10 * time.Millisecond):
	}
	close(unblock)
	err := <-done
	closedHelperFailureCheck(t, err, callback, cleanup[0], cleanup[1], cleanup[2], cleanup[3], context.Canceled)
	closedHelperClosedOnce(t, f)
}
func TestClosedHelperDeterministicNativeJoin(t *testing.T) {
	f := newClosedHelperFixture(t)
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	entered, unblock := make(chan struct{}), make(chan struct{})
	done := make(chan error, 1)
	native := errors.New("private-native")
	f.beforeCheck = func() {
		if f.checks == 1 {
			close(entered)
			<-unblock
		}
	}
	f.failCheck = 1
	f.checkErr = native
	go func() { done <- f.run(ctx, nil) }()
	<-entered
	cancel()
	select {
	case <-done:
		t.Fatal("native return abandoned")
	case <-time.After(10 * time.Millisecond):
	}
	close(unblock)
	closedHelperFailureCheck(t, <-done, native, context.Canceled)
	closedHelperClosedOnce(t, f)
}
func TestClosedHelperDeterministicPanicRetainsCause(t *testing.T) {
	for _, nested := range []bool{false, true} {
		f := newClosedHelperFixture(t)
		cause := errors.New("private-panic /never-in-public-text")
		err := f.run(context.Background(), func(s helper) error {
			if nested {
				return s.withFiles(context.Background(), func(context.Context, client.UpdaterFiles, release.HelperRequest, time.Time) error { panic(cause) })
			}
			panic(cause)
		})
		closedHelperFailureCheck(t, err, cause)
		closedHelperClosedOnce(t, f)
	}
}
func TestClosedHelperDeterministicEnteredBorrowJoined(t *testing.T) {
	f := newClosedHelperFixture(t)
	entered, unblock := make(chan struct{}), make(chan struct{})
	done := make(chan error, 1)
	var scoped helper
	closed := make(chan struct{})
	go func() {
		done <- f.run(context.Background(), func(s helper) error {
			go func() {
				_ = s.withFiles(context.Background(), func(context.Context, client.UpdaterFiles, release.HelperRequest, time.Time) error {
					scoped = s
					close(entered)
					<-unblock
					return nil
				})
			}()
			<-entered
			return nil
		})
	}()
	<-entered
	select {
	case <-done:
		t.Fatal("entered borrow abandoned")
	default:
	}
	go func() {
		for {
			scoped.state.mu.Lock()
			active := scoped.state.active
			scoped.state.mu.Unlock()
			if !active {
				close(closed)
				return
			}
			time.Sleep(time.Millisecond)
		}
	}()
	select {
	case <-closed:
	case <-time.After(time.Second):
		t.Fatal("scope did not end")
	}
	close(unblock)
	closedHelperFailureCheck(t, <-done)
	closedHelperClosedOnce(t, f)
}

func TestClosedHelperDeterministicAcquireAndTakeFailure(t *testing.T) {
	cause := errors.New("private-constructor-or-acquire")
	f := newClosedHelperFixture(t)
	f.acquireErr = cause
	closedHelperFailureCheck(t, f.run(context.Background(), nil), cause)
	if f.callback != 0 || f.acquired != 1 {
		t.Fatal("acquire failure admitted callback")
	}
	closedHelperClosedOnce(t, f)
	f = newClosedHelperFixture(t)
	deps := f.deps()
	take := deps.take
	deps.take = func() (client.UpdaterInput, client.UpdaterChannels, client.UpdaterLease, error) {
		i, c, l, _ := take()
		return i, c, l, cause
	}
	closedHelperFailureCheck(t, withClosed(context.Background(), f.until, func(helper) error { t.Fatal("constructor failure callback"); return nil }, deps), cause)
	if !reflect.DeepEqual(f.events, []string{"take", "channels-close", "input-close"}) {
		t.Fatal("constructor transfer cleanup", f.events)
	}
}

func TestClosedHelperDeterministicCleanupRetainedByCopies(t *testing.T) {
	f := newClosedHelperFixture(t)
	cause := errors.New("private-final-cleanup")
	f.channelClose = cause
	var retained helper
	closedHelperFailureCheck(t, f.run(context.Background(), func(s helper) error { retained = s; return nil }), cause)
	closedHelperFailureCheck(t, retained.unknown(), cause)
	before := f.checks
	closedHelperFailureCheck(t, retained.reverify(context.Background(), retained.state.request), cause)
	if f.checks != before {
		t.Fatal("cleanup-unknown copy did I/O")
	}
}
func TestClosedHelperDeterministicFreshCallbackContext(t *testing.T) {
	f := newClosedHelperFixture(t)
	ctx, cancel := context.WithCancelCause(context.Background())
	defer cancel(nil)
	cause := errors.New("private-original-cancellation")
	err := f.run(ctx, func(s helper) error {
		return s.withFiles(context.Background(), func(effective context.Context, _ client.UpdaterFiles, _ release.HelperRequest, _ time.Time) error {
			cancel(cause)
			if effective.Err() != context.Canceled {
				t.Fatal("fresh context lost original cancellation")
			}
			return effective.Err()
		})
	})
	closedHelperFailureCheck(t, err, cause, context.Canceled)
}
func TestClosedHelperDeterministicNoReadOnInvalidBounds(t *testing.T) {
	f := newClosedHelperFixture(t)
	closedHelperFailureCheck(t, f.run(nil, nil))
	if !reflect.DeepEqual(f.events, []string{"take", "channels-close", "input-close"}) {
		t.Fatal("invalid bounds reached work")
	}
}

func TestClosedHelperDeterministicTypedNilCause(t *testing.T) {
	f := newClosedHelperFixture(t)
	var cause *updaterdomain.Failure
	closedHelperFailureCheck(t, f.run(context.Background(), func(helper) error { return cause }), cause)
	closedHelperClosedOnce(t, f)
}

// Readiness seam tests. The seam is symbolic: they prove ordering, refusal
// containment, bound reuse and uncertainty retention, not the native journal,
// app trees or Darwin custody (those belong to the production composition lane).
func closedHelperReadyFailure(t *testing.T, err error) *updaterdomain.Failure {
	t.Helper()
	var failure *updaterdomain.Failure
	if !errors.As(err, &failure) {
		t.Fatal("failure lost its closed classification", err)
	}
	return failure
}

func TestClosedHelperReadinessPrecedesFrameAndIsRetained(t *testing.T) {
	for _, action := range []string{"apply", "rollback"} {
		t.Run(action, func(t *testing.T) {
			f := newClosedHelperFixture(t)
			r := closedHelperRequestFixture()
			r["action"] = action
			f.input = closedHelperJSON(t, r)
			f.continuation = closedHelperJSON(t, closedHelperContinuation(r))
			f.readyResult = &executionapp.Readiness{}
			if e := f.run(context.Background(), func(s helper) error {
				if s.state.readiness != f.readyResult || s.state.milestone == nil || s.state.milestone != f.readyMilestone {
					t.Fatal("readiness or milestone not retained for a later execution step")
				}
				return nil
			}); e != nil {
				t.Fatal(e)
			}
			if f.readyCalls != 1 || f.framesAtReady != 0 {
				t.Fatal("readiness did not precede the only ACK attempt", f.readyCalls, f.framesAtReady)
			}
			// Exactly the first custody proof precedes readiness; a fresh proof follows it.
			if f.readyChecks != 1 || f.events[len(f.events)-1] == "ready" {
				t.Fatal("readiness did not follow the first custody proof", f.readyChecks, f.events)
			}
			first, ready, emit := -1, -1, -1
			for i, e := range f.events {
				switch {
				case e == "check" && first < 0:
					first = i
				case e == "ready":
					ready = i
				case e == "emit":
					emit = i
				}
			}
			if !(first < ready && ready < emit) {
				t.Fatal("order", f.events)
			}
			if f.checks < 2 || f.events[emit-1] != "check" {
				t.Fatal("no custody fence between readiness and ACK", f.events)
			}
			closedHelperClosedOnce(t, f)
		})
	}
}

// A clean readiness refusal sends exactly one refused frame and nothing else:
// no ready frame, continuation, update lock or callback.
func TestClosedHelperReadinessRefusalSendsOnlyTheRefusedFrame(t *testing.T) {
	for _, tc := range []struct{ action, code string }{{"apply", "operation_exists"}, {"apply", "staged_missing"}, {"rollback", "closed_rollback_pair"}, {"rollback", "closed_rollback_journal_changed"}} {
		t.Run(tc.action+"-"+tc.code, func(t *testing.T) {
			f := newClosedHelperFixture(t)
			r := closedHelperRequestFixture()
			r["action"] = tc.action
			f.input = closedHelperJSON(t, r)
			f.continuation = closedHelperJSON(t, closedHelperContinuation(r))
			f.readyErr = &executionapp.Failure{Code: tc.code, Phase: "refused"}
			err := f.run(context.Background(), nil)
			refused, ok := err.(*refused)
			if !ok || refused.code != tc.code || refused.phase != "refused" || refused.operationID != closedHelperEntryTestID {
				t.Fatalf("clean readiness refusal was not reported as refused: %#v", err)
			}
			if len(f.frames) != 1 || !bytes.Contains(f.frames[0], []byte(`"phase":"refused"`)) || !bytes.Contains(f.frames[0], []byte(`"error":"`+tc.code+`"`)) {
				t.Fatalf("frames %q", f.frames)
			}
			if closedHelperHas(f.events, "continue") || f.acquired != 0 || f.callback != 0 || f.execCalls != 0 {
				t.Fatal("refusal reached continuation authority", f.events)
			}
			closedHelperClosedOnce(t, f)
		})
	}
}

func TestClosedHelperReadinessErrorsAndNilResultAreContained(t *testing.T) {
	cause := errors.New("private-readiness-native-cause")
	for _, mode := range []string{"opaque", "internal", "uncertain", "nil-result", "missing-seam"} {
		t.Run(mode, func(t *testing.T) {
			f := newClosedHelperFixture(t)
			deps := f.deps()
			var captured helper
			switch mode {
			case "opaque":
				f.readyErr = cause
			case "internal":
				f.readyErr = &executionapp.Failure{Code: "internal", Phase: "refused", Internal: true}
			case "uncertain":
				f.readyErr = &executionapp.Failure{Code: "canceled", Phase: "refused", Uncertain: true, Cause: cause}
			case "nil-result":
				deps.ready = func(_ context.Context, _ capability.UpdaterMilestone, helper helper) (capability.UpdaterReadiness, error) {
					captured = helper
					return nil, nil
				}
			case "missing-seam":
				deps.ready = nil
			}
			err := withClosed(context.Background(), f.until, func(helper) error { t.Fatal("callback"); return nil }, deps)
			closedHelperFailureCheck(t, err)
			if mode == "opaque" || mode == "uncertain" {
				closedHelperFailureCheck(t, err, cause)
			}
			if !closedHelperReadyFailure(t, err).Uncertain() {
				t.Fatal("unproven readiness failure was classified as a clean refusal")
			}
			if mode == "nil-result" && (captured.state == nil || captured.unknown() == nil) {
				t.Fatal("a nil readiness result did not retain uncertainty in its preflight scope")
			}
			if len(f.frames) != 0 || f.acquired != 0 {
				t.Fatal("failure exposed a frame or acquired the update lock")
			}
			closedHelperClosedOnce(t, f)
		})
	}
}

func TestClosedHelperReadinessUsesOriginalBound(t *testing.T) {
	t.Run("elapses-inside-readiness", func(t *testing.T) {
		f := newClosedHelperFixture(t)
		f.until = time.Now().Add(40 * time.Millisecond)
		// A caller deadline far beyond the original bound must not extend it.
		parent, cancel := context.WithTimeout(context.Background(), time.Hour)
		defer cancel()
		f.beforeReady = func(ctx context.Context) {
			if d, ok := ctx.Deadline(); !ok || d.After(f.until) {
				t.Error("readiness context deadline extends the original bound", d, f.until)
			}
			time.Sleep(time.Until(f.until) + 2*time.Millisecond)
		}
		err := f.run(parent, nil)
		closedHelperFailureCheck(t, err, context.DeadlineExceeded)
		if len(f.frames) != 0 || f.callback != 0 {
			t.Fatal("late readiness reached the frame")
		}
		closedHelperClosedOnce(t, f)
	})
	t.Run("cancelled-inside-readiness", func(t *testing.T) {
		f := newClosedHelperFixture(t)
		ctx, cancel := context.WithCancelCause(context.Background())
		defer cancel(nil)
		native := errors.New("private-readiness-cancellation")
		f.beforeReady = func(context.Context) { cancel(native) }
		f.readyErr = context.Canceled
		err := f.run(ctx, nil)
		closedHelperFailureCheck(t, err, context.Canceled, native)
		if len(f.frames) != 0 || f.callback != 0 {
			t.Fatal("cancelled readiness reached the frame")
		}
		closedHelperClosedOnce(t, f)
	})
}

func TestClosedHelperReadinessPanicIsJoinedAndRetained(t *testing.T) {
	f := newClosedHelperFixture(t)
	cause := errors.New("private-readiness-panic /never-in-public-text")
	f.readyPanic = cause
	err := f.run(context.Background(), nil)
	closedHelperFailureCheck(t, err, cause)
	if !closedHelperReadyFailure(t, err).Uncertain() {
		t.Fatal("readiness panic was not unknown")
	}
	if strings.Contains(err.Error(), "private") {
		t.Fatal("panic text exposed")
	}
	if len(f.frames) != 0 || f.acquired != 0 || f.callback != 0 {
		t.Fatal("panic exposed a frame or reached continuation authority")
	}
	// The preflight scope retains the uncertainty and is permanently closed.
	closedHelperFailureCheck(t, f.readyHelper.unknown(), cause)
	before := f.checks
	closedHelperFailureCheck(t, f.readyHelper.reverify(context.Background(), f.readyHelper.state.request))
	if f.checks != before {
		t.Fatal("ended preflight scope performed native work")
	}
	closedHelperClosedOnce(t, f)
}

func TestClosedHelperReadinessScopeEndsBeforeFrame(t *testing.T) {
	f := newClosedHelperFixture(t)
	if err := f.run(context.Background(), nil); err != nil {
		t.Fatal(err)
	}
	before := f.checks
	closedHelperFailureCheck(t, f.readyHelper.reverify(context.Background(), f.readyHelper.state.request))
	if f.checks != before {
		t.Fatal("retained preflight scope renewed native authority")
	}
	// Preflight and callback scopes are distinct owners.
	if f.readyHelper.state.milestone != nil || f.readyHelper.state.readiness != nil {
		t.Fatal("preflight scope retained execution inputs")
	}
}

func TestClosedHelperRelaunchRefusedBeforeAnyIO(t *testing.T) {
	f := newClosedHelperFixture(t)
	r := closedHelperRequestFixture()
	r["relaunch"] = true
	f.input = closedHelperJSON(t, r)
	f.continuation = closedHelperJSON(t, closedHelperContinuation(r))
	closedHelperFailureCheck(t, f.run(context.Background(), nil))
	for _, e := range []string{"borrow", "open", "admission", "ready", "emit", "acquire", "callback", "execute"} {
		if closedHelperHas(f.events, e) {
			t.Fatalf("relaunch request reached %s: %v", e, f.events)
		}
	}
	if len(f.frames) != 0 || f.callback != 0 || f.execCalls != 0 {
		t.Fatal("relaunch request produced a frame or ran")
	}
	closedHelperClosedInputs(t, f)
}

// closedHelperClosedInputs: a request refused before routes still closes the
// two transport owners exactly once.
func closedHelperClosedInputs(t *testing.T, f *closedHelperFixture) {
	t.Helper()
	for _, s := range []string{"input-close", "channels-close"} {
		n := 0
		for _, e := range f.events {
			if e == s {
				n++
			}
		}
		if n != 1 {
			t.Fatalf("%s count %d: %v", s, n, f.events)
		}
	}
}

// The closed entry admits exactly a confirmed-closed predecessor with its lease
// identity and an explicit location, for apply or rollback without relaunch.
// Every other shape is unknown before custody, without a frame or an ID.
func TestClosedHelperAdmitsOnlyTheClosedSubset(t *testing.T) {
	for _, tc := range []struct {
		name   string
		mutate func(map[string]any)
		admit  bool
	}{
		{"apply", func(map[string]any) {}, true},
		{"rollback", func(r map[string]any) { r["action"] = "rollback" }, true},
		{"shared-location", func(r map[string]any) { r["installLocation"] = "shared" }, true},
		{"recover", func(r map[string]any) { r["action"] = "recover" }, false},
		{"recover-relaunch", func(r map[string]any) { r["action"], r["relaunch"] = "recover", true }, false},
		{"apply-relaunch", func(r map[string]any) { r["relaunch"] = true }, false},
		{"rollback-relaunch", func(r map[string]any) { r["action"], r["relaunch"] = "rollback", true }, false},
		{"no-predecessor", func(r map[string]any) { delete(r, "predecessor"); delete(r, "leaseIdentity") }, false},
		{"no-lease-identity", func(r map[string]any) { delete(r, "leaseIdentity") }, false},
		{"no-location", func(r map[string]any) { delete(r, "installLocation") }, false},
		{"live-predecessor-kind", func(r map[string]any) { r["predecessor"].(map[string]any)["kind"] = "live" }, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			f := newClosedHelperFixture(t)
			r := closedHelperRequestFixture()
			tc.mutate(r)
			f.input = closedHelperJSON(t, r)
			f.continuation = closedHelperJSON(t, closedHelperContinuation(r))
			line, exit := closedHelperEntryRun(t, f)
			if closedHelperHas(f.events, "borrow") != tc.admit {
				t.Fatalf("custody reached = %t, want %t: %v", !tc.admit, tc.admit, f.events)
			}
			if !tc.admit && (exit != 79 || string(line) != `{"phase": "unknown", "error": "internal"}`+"\n" || len(f.frames) != 0) {
				t.Fatalf("refused shape: exit %d line %q frames %d", exit, line, len(f.frames))
			}
			if tc.admit && exit != 0 {
				t.Fatalf("admitted shape: exit %d line %q", exit, line)
			}
		})
	}
}

// The closed helper still refuses recover, with or without relaunch.
func TestClosedHelperStillRefusesRecoverWithRelaunch(t *testing.T) {
	for _, relaunch := range []bool{false, true} {
		f := newClosedHelperFixture(t)
		r := closedHelperRequestFixture()
		r["action"], r["relaunch"] = "recover", relaunch
		f.input = closedHelperJSON(t, r)
		closedHelperFailureCheck(t, f.run(context.Background(), nil))
		if closedHelperHas(f.events, "borrow") || f.callback != 0 || len(f.frames) != 0 {
			t.Fatalf("relaunch=%v: unsupported request reached native custody", relaunch)
		}
	}
}

// The closed helper supplies no launch capability, and still refuses relaunch
// before any IO.
func TestClosedHelperExecutionCarriesNoRelaunchCapabilities(t *testing.T) {
	f := newClosedHelperFixture(t)
	var seen execution
	f.execFn = func(_ context.Context, in execution) (*capability.UpdaterResult, error) {
		seen = in
		return &capability.UpdaterResult{Phase: "verified"}, nil
	}
	err := f.run(context.Background(), func(s helper) error {
		_, e := s.execute(context.Background())
		return e
	})
	if err != nil || f.execCalls != 1 || seen.relaunch != nil {
		t.Fatal("closed execution carried relaunch capabilities", err, f.execCalls, seen.relaunch)
	}
}

// The closed composition logs only the execution recheck around the one
// Execute; it writes no record of its own for a pre-ACK refusal or a later
// custody failure.
func TestReleaseHelperLogClosedOrder(t *testing.T) {
	recheck := 0
	probe := newClosedHelperFixture(t)
	probe.execFn = func(context.Context, execution) (*capability.UpdaterResult, error) {
		recheck = probe.checks
		return &capability.UpdaterResult{Phase: "verified"}, nil
	}
	if _, exit := closedHelperEntryRun(t, probe); exit != 0 || recheck == 0 {
		t.Fatal("control run", exit, recheck)
	}
	for _, tc := range []struct {
		name string
		set  func(*closedHelperFixture)
		want []string
	}{
		{"success", func(*closedHelperFixture) {}, []string{"execution_recheck_started:", "execution_recheck_completed:"}},
		{"pre-ack-refusal", func(f *closedHelperFixture) {
			f.readyErr = &executionapp.Failure{Phase: "refused", Code: "operation_exists"}
		}, nil},
		{"post-ack-failure", func(f *closedHelperFixture) { f.continueErr = errors.New("private") }, nil},
		{"recheck-classified", func(f *closedHelperFixture) {
			f.failCheck, f.checkErr = recheck, &executionapp.Failure{Phase: "refused", Code: "lease_changed"}
		}, []string{"execution_recheck_started:", "execution_recheck_failed:lease_changed"}},
		{"recheck-opaque", func(f *closedHelperFixture) { f.failCheck, f.checkErr = recheck, errors.New("private") }, []string{"execution_recheck_started:", "execution_recheck_failed:helper_failed"}},
		{"execution-failure", func(f *closedHelperFixture) {
			f.execFn = func(context.Context, execution) (*capability.UpdaterResult, error) {
				return nil, &executionapp.Failure{Phase: "new_installed", Code: "move_uncertain", Uncertain: true}
			}
		}, []string{"execution_recheck_started:", "execution_recheck_completed:"}},
		{"post-execute-fence", func(f *closedHelperFixture) { f.failCheck, f.checkErr = recheck+1, errors.New("private") }, []string{"execution_recheck_started:", "execution_recheck_completed:"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			files := &recordFiles{}
			f := newClosedHelperFixture(t)
			f.routesFiles = files
			tc.set(f)
			closedHelperEntryRun(t, f)
			requireRecords(t, files, tc.want...)
		})
	}
}
