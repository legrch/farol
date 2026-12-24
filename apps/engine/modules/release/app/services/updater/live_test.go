package updater

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"github.com/legrch/farol/apps/engine/modules/release/app/ports/capability"
	"github.com/legrch/farol/apps/engine/modules/release/app/ports/client"
	executionapp "github.com/legrch/farol/apps/engine/modules/release/app/services/execution"
	inputapp "github.com/legrch/farol/apps/engine/modules/release/app/services/input"
	protocolapp "github.com/legrch/farol/apps/engine/modules/release/app/services/protocol"
	"github.com/legrch/farol/apps/engine/modules/release/app/services/recovery"
	"github.com/legrch/farol/apps/engine/modules/release/app/services/wait"
	release "github.com/legrch/farol/apps/engine/modules/release/domain"
	inputnative "github.com/legrch/farol/apps/engine/modules/release/infra/native/input"
	protocolnative "github.com/legrch/farol/apps/engine/modules/release/infra/native/protocol"
	"github.com/legrch/farol/apps/engine/modules/release/infra/native/route"
	"os"
	"reflect"
	"strings"
	"testing"
	"time"
)

// These witnesses use private SYMBOLIC seams only. They never wrap descriptors 3
// or 4 of the test process and never reach a native owner; the Darwin lane
// exercises the real compiled entry against a real scratch predecessor.

// liveHelperRequestFixture is the closed fixture minus its closed-predecessor
// proof: a live predecessor request.
func liveHelperRequestFixture() map[string]any {
	r := closedHelperRequestFixture()
	delete(r, "predecessor")
	delete(r, "leaseIdentity")
	return r
}

type liveHelperFixture struct {
	events    []string
	input     []byte
	frames    [][]byte
	until     time.Time
	now       time.Time
	waitUntil time.Time
	captured  release.HelperRequest

	captureErr, confirmErr, waitErr, quitErr, acquireErr, emitErr error
	goneErr                                                       error
	waitPanic                                                     any
	failCheck, checks, acquired                                   int
	checkErr                                                      error
	readyErr, channelClose                                        error
	beforeReady                                                   func(helper)
	routesPreErr, routeClose                                      error
	beforeRoutes                                                  func()
	routesFiles                                                   client.UpdaterFiles
	readyCalls, execCalls                                         int
	framesAtReady                                                 int
	execFn                                                        func(context.Context, execution) (*capability.UpdaterResult, error)
}

func newLiveHelperFixture(t *testing.T, mutate ...func(map[string]any)) *liveHelperFixture {
	t.Helper()
	r := liveHelperRequestFixture()
	for _, m := range mutate {
		m(r)
	}
	return &liveHelperFixture{input: closedHelperJSON(t, r), until: time.Now().Add(10 * time.Second), now: time.Now(), routesFiles: &recordFiles{}}
}
func (f *liveHelperFixture) event(s string) { f.events = append(f.events, s) }

type liveHelperFixtureChannels struct{ f *liveHelperFixture }

func (c liveHelperFixtureChannels) Emit(_ context.Context, _ time.Time, b []byte) error {
	c.f.event("emit")
	c.f.frames = append(c.f.frames, append([]byte(nil), b...))
	return c.f.emitErr
}
func (c liveHelperFixtureChannels) Close() error {
	c.f.event("channels-close")
	return c.f.channelClose
}

type liveHelperFixtureInput struct{ f *liveHelperFixture }

func (r liveHelperFixtureInput) Read(_ context.Context, u time.Time) ([]byte, error) {
	r.f.event("read")
	r.f.until = u
	return append([]byte(nil), r.f.input...), nil
}
func (r liveHelperFixtureInput) Close() error { r.f.event("input-close"); return nil }

type liveHelperFixtureRoutes struct{ f *liveHelperFixture }

func (r liveHelperFixtureRoutes) WithFiles(_ context.Context, fn func(client.UpdaterFiles) error) error {
	r.f.event("with-files")
	if r.f.beforeRoutes != nil {
		r.f.beforeRoutes()
	}
	if r.f.routesPreErr != nil {
		return r.f.routesPreErr
	}
	return fn(r.f.routesFiles)
}
func (r liveHelperFixtureRoutes) Close() error { r.f.event("routes-close"); return r.f.routeClose }

type liveHelperFixtureAdmission struct{ f *liveHelperFixture }

func (a liveHelperFixtureAdmission) Check(context.Context) error {
	a.f.event("check")
	a.f.checks++
	if a.f.failCheck == a.f.checks {
		return a.f.checkErr
	}
	return nil
}
func (a liveHelperFixtureAdmission) AcquireUpdate(context.Context) error {
	a.f.event("acquire")
	a.f.acquired++
	return a.f.acquireErr
}
func (a liveHelperFixtureAdmission) Capture(context.Context) error {
	a.f.event("capture")
	return a.f.captureErr
}
func (a liveHelperFixtureAdmission) Confirm(context.Context) error {
	a.f.event("confirm")
	return a.f.confirmErr
}
func (a liveHelperFixtureAdmission) Wait(_ context.Context, until time.Time) error {
	a.f.event("wait")
	a.f.waitUntil = until
	if a.f.waitPanic != nil {
		panic(a.f.waitPanic)
	}
	return a.f.waitErr
}
func (a liveHelperFixtureAdmission) Quit(context.Context) error {
	a.f.event("quit")
	return a.f.quitErr
}
func (a liveHelperFixtureAdmission) Gone(_ context.Context, until time.Time) error {
	a.f.event("gone")
	a.f.waitUntil = until
	return a.f.goneErr
}
func (a liveHelperFixtureAdmission) Close() error { a.f.event("admission-close"); return nil }

func (f *liveHelperFixture) deps() liveDependencies {
	return liveDependencies{
		now: func() time.Time { return f.now },
		ready: func(_ context.Context, _ capability.UpdaterMilestone, h helper) (capability.UpdaterReadiness, error) {
			f.event("ready")
			f.readyCalls++
			f.framesAtReady = len(f.frames)
			if f.beforeReady != nil {
				f.beforeReady(h)
			}
			if f.readyErr != nil {
				return nil, f.readyErr
			}
			return &executionapp.Readiness{}, nil
		},
		execute: func(ctx context.Context, in execution) (*capability.UpdaterResult, error) {
			f.event("execute")
			f.execCalls++
			if f.execFn != nil {
				return f.execFn(ctx, in)
			}
			return &capability.UpdaterResult{Phase: "verified"}, nil
		},
		take: func() (client.UpdaterInput, client.UpdaterAck, error) {
			f.event("take")
			return liveHelperFixtureInput{f}, liveHelperFixtureChannels{f}, nil
		},
		open: func(_ context.Context, r release.HelperRequest, _ time.Time) (client.UpdaterRoutes, error) {
			f.event("open")
			f.captured = requestCopy(r)
			return liveHelperFixtureRoutes{f}, nil
		},
		admission: func(_ client.UpdaterFiles, r release.HelperRequest, _ []byte, _ time.Time) (client.UpdaterLiveAdmission, error) {
			f.event("admission")
			if !reflect.DeepEqual(r, f.captured) {
				panic("binding changed")
			}
			return liveHelperFixtureAdmission{f}, nil
		},
		shared: testShared(),
	}
}

func (f *liveHelperFixture) entry() ([]byte, int) {
	return liveEntryLine(context.Background(), time.Now().Add(10*time.Second), f.deps())
}

func (f *liveHelperFixture) count(s string) int {
	n := 0
	for _, e := range f.events {
		if e == s {
			n++
		}
	}
	return n
}

func (f *liveHelperFixture) closedOnce(t *testing.T) {
	t.Helper()
	for _, s := range []string{"input-close", "channels-close", "routes-close", "admission-close"} {
		if n := f.count(s); n != 1 {
			t.Fatalf("%s count %d: %v", s, n, f.events)
		}
	}
}

func liveHelperSequence(t *testing.T, got []string, want ...string) {
	t.Helper()
	next := 0
	for _, e := range got {
		if next < len(want) && e == want[next] {
			next++
		}
	}
	if next != len(want) {
		t.Fatalf("order %v does not contain subsequence %v", got, want)
	}
}

const liveHelperUnknownLine = `{"phase": "unknown", "error": "internal", "operationId": "` + closedHelperEntryTestID + `"}` + "\n"

// The Python live order (update_helper.py run(): update_lock, initial_marker,
// readiness trees, process_start, waiting_for_exit, wait_exit, owner_lease +
// confirmed_quit) is the contract. No custody check may sit between the frame and
// the exit: the desktop quits on the frame and its marker is meant to vanish.
func TestLiveHelperDeterministicOrder(t *testing.T) {
	for _, action := range []string{"apply", "rollback"} {
		t.Run(action, func(t *testing.T) {
			f := newLiveHelperFixture(t, func(r map[string]any) { r["action"] = action })
			phase := map[string]string{"apply": "verified", "rollback": "rolled_back"}[action]
			f.execFn = func(context.Context, execution) (*capability.UpdaterResult, error) {
				return &capability.UpdaterResult{Phase: phase}, nil
			}
			line, exit := f.entry()
			if want := `{"phase": "` + phase + `", "operationId": "` + closedHelperEntryTestID + `"}` + "\n"; exit != 0 || string(line) != want {
				t.Fatalf("exit %d line %q", exit, line)
			}
			liveHelperSequence(t, f.events,
				"take", "read", "open", "with-files", "admission", "check", "acquire", "check", "capture", "check",
				"ready", "confirm", "check", "emit", "wait", "quit", "check", "execute", "check")
			// emit -> wait -> quit: nothing observes custody in between.
			var between []string
			in := false
			for _, e := range f.events {
				if e == "emit" {
					in = true
					continue
				}
				if e == "quit" {
					in = false
				}
				if in {
					between = append(between, e)
				}
			}
			if !reflect.DeepEqual(between, []string{"wait"}) {
				t.Fatalf("events between the frame and Quit proof: %v", between)
			}
			if f.framesAtReady != 0 || f.readyCalls != 1 || f.execCalls != 1 || len(f.frames) != 1 || f.acquired != 1 {
				t.Fatalf("ready frames %d ready %d exec %d frames %d acquired %d", f.framesAtReady, f.readyCalls, f.execCalls, len(f.frames), f.acquired)
			}
			f.closedOnce(t)
		})
	}
}

func TestLiveHelperFrameIsWaitingForExitForThisRequest(t *testing.T) {
	f := newLiveHelperFixture(t)
	if _, exit := f.entry(); exit != 0 {
		t.Fatal("exit", exit)
	}
	protocol, err := protocolapp.Binder{Parser: inputapp.NewRequests(inputnative.JSONDecoder{}), Codec: protocolnative.JSONCodec{}}.Bind(context.Background(), f.input)
	if err != nil {
		t.Fatal(err)
	}
	want, err := protocol.BuildHandoff(context.Background(), protocolapp.WaitingForExit, nil)
	if err != nil || len(f.frames) != 1 || !bytes.Equal(f.frames[0], want) {
		t.Fatalf("frame %q want %q err %v", f.frames, want, err)
	}
	for _, field := range []string{`"predecessor":`, `"leaseIdentity":`, "closed_predecessor_ready"} {
		if bytes.Contains(f.frames[0], []byte(field)) {
			t.Fatalf("live frame carries %s: %s", field, f.frames[0])
		}
	}
}

// Offline recover, a closed predecessor and a legacy-optional location are all
// refused before ANY routes, lock, frame or effect. Relaunch apply and rollback
// are accepted (the relaunch tests in this file), as is recover WITH relaunch
// (the recover tests in this file).
func TestLiveHelperRefusalsBeforeAnyEffect(t *testing.T) {
	for name, m := range map[string]func(map[string]any){
		"recover": func(r map[string]any) { r["action"] = "recover" },
		"closed-predecessor": func(r map[string]any) {
			c := closedHelperRequestFixture()
			r["predecessor"], r["leaseIdentity"] = c["predecessor"], c["leaseIdentity"]
		},
		"no-install-location": func(r map[string]any) { delete(r, "installLocation") },
	} {
		t.Run(name, func(t *testing.T) {
			f := newLiveHelperFixture(t, m)
			line, exit := f.entry()
			if exit != 79 || string(line) != `{"phase": "unknown", "error": "internal"}`+"\n" {
				t.Fatalf("exit %d line %q", exit, line)
			}
			for _, e := range []string{"open", "with-files", "admission", "acquire", "capture", "ready", "confirm", "emit", "wait", "quit", "execute"} {
				if f.count(e) != 0 {
					t.Fatalf("refusal reached %s: %v", e, f.events)
				}
			}
			if len(f.frames) != 0 {
				t.Fatal("refusal emitted a frame")
			}
		})
	}
}

// Every pre-frame failure that is not a provably clean refusal exposes nothing:
// no ACK, no wait, no Execute. Clean refusals are in refusal_test.go.
func TestLiveHelperPreACKFailuresExposeNothing(t *testing.T) {
	boom := errors.New("boom")
	for name, set := range map[string]func(*liveHelperFixture){
		"first-check": func(f *liveHelperFixture) { f.failCheck, f.checkErr = 1, boom },
		"acquire":     func(f *liveHelperFixture) { f.acquireErr = boom },
		"marker":      func(f *liveHelperFixture) { f.captureErr = boom },
		"readiness": func(f *liveHelperFixture) {
			f.readyErr = &executionapp.Failure{Phase: "refused", Code: "operation_exists", Uncertain: true}
		},
		"identity": func(f *liveHelperFixture) {
			f.confirmErr = &wait.Failure{Code: "process_identity", Uncertain: true}
		},
		"check-pre-ack":   func(f *liveHelperFixture) { f.failCheck, f.checkErr = 4, boom },
		"check-post-lock": func(f *liveHelperFixture) { f.failCheck, f.checkErr = 2, boom },
	} {
		t.Run(name, func(t *testing.T) {
			f := newLiveHelperFixture(t)
			set(f)
			line, exit := f.entry()
			// The ID is learned when the readiness scope holds the parsed request;
			// an earlier failure names none, exactly like the closed entry.
			want := `{"phase": "unknown", "error": "internal"}` + "\n"
			if f.readyCalls > 0 {
				want = liveHelperUnknownLine
			}
			if exit != 79 || string(line) != want {
				t.Fatalf("exit %d line %q want %q", exit, line, want)
			}
			if len(f.frames) != 0 || f.count("emit") != 0 || f.count("wait") != 0 || f.count("quit") != 0 || f.execCalls != 0 {
				t.Fatalf("pre-ACK failure escaped: %v", f.events)
			}
			f.closedOnce(t)
		})
	}
}

// The process identity is positively confirmed BEFORE the desktop is told to
// exit: a start mismatch / pid reuse sends only the refused frame (never the
// waiting_for_exit frame) and never waits.
func TestLiveHelperIdentityPrecedesTheFrame(t *testing.T) {
	f := newLiveHelperFixture(t)
	f.confirmErr = &wait.Failure{Code: "process_reused"}
	if _, exit := f.entry(); exit != 70 {
		t.Fatal("exit", exit)
	}
	liveHelperSequence(t, f.events, "ready", "confirm", "emit", "admission-close")
	if f.count("emit") != 1 || f.count("wait") != 0 || f.execCalls != 0 || len(f.frames) != 1 || !bytes.Contains(f.frames[0], []byte(`"phase":"refused"`)) {
		t.Fatal("identity failure reached the waiting frame", f.events, f.frames)
	}
}

// After the frame the outcome of the desktop is unknown: every failure is 79,
// no Quit proof is sought without an observed exit, and Execute is never reached.
func TestLiveHelperPostFrameFailuresAreUnknownAndNeverExecute(t *testing.T) {
	boom := errors.New("boom")
	for name, set := range map[string]func(*liveHelperFixture){
		"emit":         func(f *liveHelperFixture) { f.emitErr = boom },
		"exit-never":   func(f *liveHelperFixture) { f.waitErr = &wait.Failure{Code: "process_running"} },
		"pid-reused":   func(f *liveHelperFixture) { f.waitErr = &wait.Failure{Code: "process_reused"} },
		"wait-unknown": func(f *liveHelperFixture) { f.waitErr = &wait.Failure{Code: "process_unknown", Uncertain: true} },
		"wait-panic":   func(f *liveHelperFixture) { f.waitPanic = "wait" },
		"quit":         func(f *liveHelperFixture) { f.quitErr = boom },
		"check-post-q": func(f *liveHelperFixture) { f.failCheck, f.checkErr = 5, boom },
	} {
		t.Run(name, func(t *testing.T) {
			f := newLiveHelperFixture(t)
			set(f)
			line, exit := f.entry()
			if exit != 79 || string(line) != liveHelperUnknownLine {
				t.Fatalf("exit %d line %q events %v", exit, line, f.events)
			}
			if f.execCalls != 0 {
				t.Fatalf("Execute reached: %v", f.events)
			}
			if name == "exit-never" || name == "pid-reused" || name == "wait-unknown" || name == "wait-panic" {
				if f.count("quit") != 0 {
					t.Fatal("Quit proof sought without an observed exit", f.events)
				}
			}
			f.closedOnce(t)
		})
	}
}

func TestLiveHelperExecuteFailureMapping(t *testing.T) {
	f := newLiveHelperFixture(t)
	f.execFn = func(context.Context, execution) (*capability.UpdaterResult, error) {
		return nil, &executionapp.Failure{Phase: "prepared", Code: "staged_changed"}
	}
	line, exit := f.entry()
	if want := `{"phase": "prepared", "error": "staged_changed", "operationId": "` + closedHelperEntryTestID + `"}` + "\n"; exit != 70 || string(line) != want {
		t.Fatalf("exit %d line %q", exit, line)
	}
	f = newLiveHelperFixture(t)
	f.execFn = func(context.Context, execution) (*capability.UpdaterResult, error) {
		return nil, &executionapp.Failure{Phase: "new_installed", Code: "x", Uncertain: true}
	}
	if line, exit = f.entry(); exit != 79 || string(line) != liveHelperUnknownLine {
		t.Fatalf("exit %d line %q", exit, line)
	}
}

// The wait budget is the request's waitSeconds, counted from the wait, and can
// only tighten the original absolute bound, never extend it.
func TestLiveHelperWaitBudgetNeverExtendsTheOriginalBound(t *testing.T) {
	f := newLiveHelperFixture(t)
	if _, exit := liveEntryLine(context.Background(), f.now.Add(time.Hour), f.deps()); exit != 0 {
		t.Fatal("exit", exit)
	}
	if want := f.now.Add(30 * time.Second); !f.waitUntil.Equal(want) {
		t.Fatalf("wait bound %v, want waitSeconds from now %v", f.waitUntil, want)
	}
	g := newLiveHelperFixture(t)
	until := g.now.Add(5 * time.Second)
	if _, exit := liveEntryLine(context.Background(), until, g.deps()); exit != 0 {
		t.Fatal("exit", exit)
	}
	if !g.waitUntil.Equal(until) {
		t.Fatalf("wait bound %v extended past the original %v", g.waitUntil, until)
	}
}

func TestLiveHelperPanicsAreSeventyNine(t *testing.T) {
	deps := newLiveHelperFixture(t).deps()
	deps.take = func() (client.UpdaterInput, client.UpdaterAck, error) { panic("take") }
	line, exit := liveEntryLine(context.Background(), time.Now().Add(time.Second), deps)
	if exit != 79 || string(line) != `{"phase": "unknown", "error": "internal"}`+"\n" {
		t.Fatalf("exit %d line %q", exit, line)
	}
	f := newLiveHelperFixture(t)
	f.execFn = func(context.Context, execution) (*capability.UpdaterResult, error) { panic("execute") }
	if line, exit = f.entry(); exit != 79 || string(line) != liveHelperUnknownLine {
		t.Fatalf("exit %d line %q", exit, line)
	}
}

func TestLiveHelperMissingReadinessSeamIsUnknown(t *testing.T) {
	f := newLiveHelperFixture(t)
	deps := f.deps()
	deps.ready = nil
	if _, exit := liveEntryLine(context.Background(), time.Now().Add(time.Second), deps); exit != 79 || len(f.frames) != 0 {
		t.Fatal("nil readiness seam reached the frame", exit)
	}
}

// The scoped execute step sees updateHeld and the single Execute attempt, exactly
// like the closed scope: a second consumption refuses.
func TestLiveHelperScopeConsumesOneExecution(t *testing.T) {
	f := newLiveHelperFixture(t)
	var second error
	err := withLive(context.Background(), f.until, func(s helper) error {
		if _, e := s.execute(context.Background()); e != nil {
			return e
		}
		_, second = s.execute(context.Background())
		return nil
	}, f.deps())
	if err != nil || second == nil || f.execCalls != 1 {
		t.Fatalf("err %v second %v exec %d", err, second, f.execCalls)
	}
}

// The live entry admits a live predecessor (no closed proof, no lease identity)
// with an explicit location, for apply or rollback with or without relaunch, or
// recover with relaunch only.
func TestLiveHelperValidAdmitsOnlyTheLiveSubset(t *testing.T) {
	location := "legacy"
	predecessor := &release.HelperPredecessor{Kind: "confirmed_closed"}
	lease := &release.HelperIdentity{Device: "1", Inode: "2"}
	for _, action := range []string{"apply", "rollback", "recover", "other", ""} {
		for _, relaunch := range []bool{false, true} {
			for _, shape := range []string{"live", "closed-proof", "lease-identity", "no-location"} {
				r := release.HelperRequest{Action: action, Relaunch: relaunch, InstallLocation: &location}
				switch shape {
				case "closed-proof":
					r.Predecessor = predecessor
				case "lease-identity":
					r.LeaseIdentity = lease
				case "no-location":
					r.InstallLocation = nil
				}
				want := shape == "live" && (action == "apply" || action == "rollback" || action == "recover" && relaunch)
				if got := liveValid(r); got != want {
					t.Fatalf("%s relaunch=%t %s: admitted %t, want %t", action, relaunch, shape, got, want)
				}
			}
		}
	}
}

// Deterministic witnesses for the live helper's recover-with-relaunch
// composition. Every owner is a private symbolic seam: they prove acceptance,
// wiring and terminal mapping. The recovery policy itself, and the rule that only a
// verified recovery launches, are exercised over the real runtime in
// apps/engine/modules/release/infra/native/execution (milestonerecover_test.go).

func recoverWithRelaunch(r map[string]any) { r["action"], r["relaunch"] = "recover", true }

// A live recover WITH relaunch is accepted and follows the apply order exactly:
// the same custody phases, one waiting_for_exit frame, one Execute.
func TestLiveHelperAcceptsRecoverWithRelaunch(t *testing.T) {
	f := newLiveHelperFixture(t, recoverWithRelaunch)
	f.execFn = func(context.Context, execution) (*capability.UpdaterResult, error) {
		return &capability.UpdaterResult{Phase: "completed"}, nil
	}
	line, exit := f.entry()
	if want := `{"phase": "completed", "operationId": "` + closedHelperEntryTestID + `"}` + "\n"; exit != 0 || string(line) != want {
		t.Fatalf("exit %d line %q events %v", exit, line, f.events)
	}
	liveHelperSequence(t, f.events,
		"take", "read", "open", "with-files", "admission", "check", "acquire", "check", "capture", "check",
		"ready", "confirm", "check", "emit", "wait", "quit", "check", "execute", "check")
	if f.captured.Action != "recover" || !f.captured.Relaunch || f.readyCalls != 1 || f.execCalls != 1 || len(f.frames) != 1 || f.framesAtReady != 0 {
		t.Fatalf("recover request not carried: %+v ready %d exec %d frames %d", f.captured, f.readyCalls, f.execCalls, len(f.frames))
	}
	protocol, err := protocolapp.Binder{Parser: inputapp.NewRequests(inputnative.JSONDecoder{}), Codec: protocolnative.JSONCodec{}}.Bind(context.Background(), f.input)
	if err != nil {
		t.Fatal(err)
	}
	want, err := protocol.BuildHandoff(context.Background(), protocolapp.WaitingForExit, nil)
	if err != nil || !bytes.Equal(f.frames[0], want) {
		t.Fatalf("frame %q want %q err %v", f.frames[0], want, err)
	}
	f.closedOnce(t)
}

// Offline recover (relaunch false) has no production caller and stays refused
// before any IO, with the same unknown line as every other unsupported shape.
func TestLiveHelperRefusesOfflineRecover(t *testing.T) {
	f := newLiveHelperFixture(t, func(r map[string]any) { r["action"], r["relaunch"] = "recover", false })
	line, exit := f.entry()
	if exit != 79 || string(line) != `{"phase": "unknown", "error": "internal"}`+"\n" {
		t.Fatalf("exit %d line %q", exit, line)
	}
	for _, e := range []string{"open", "with-files", "admission", "acquire", "capture", "ready", "confirm", "emit", "wait", "quit", "execute"} {
		if f.count(e) != 0 {
			t.Fatalf("offline recover reached %s: %v", e, f.events)
		}
	}
	if len(f.frames) != 0 {
		t.Fatal("offline recover emitted a frame")
	}
}

// Terminal mapping for a recovery. Cancelled and rolled_back are clean exit-0
// outcomes; only a clean launch_failed (a recovery that settled verified, then
// failed to launch) is exit 70, and anything unclassified stays unknown.
func TestLiveHelperRecoverTerminalMapping(t *testing.T) {
	id := closedHelperEntryTestID
	ok := func(phase string) string { return `{"phase": "` + phase + `", "operationId": "` + id + `"}` + "\n" }
	for _, tc := range []struct {
		name   string
		result *capability.UpdaterResult
		err    error
		line   string
		exit   int
	}{
		{"verified then completed", &capability.UpdaterResult{Phase: "completed"}, nil, ok("completed"), 0},
		{"cancelled", &capability.UpdaterResult{Phase: "cancelled"}, nil, ok("cancelled"), 0},
		{"rolled_back", &capability.UpdaterResult{Phase: "rolled_back"}, nil, ok("rolled_back"), 0},
		{"launch_failed", &capability.UpdaterResult{Phase: "launch_requested", Code: "launch_failed"}, nil,
			`{"phase": "launch_requested", "error": "launch_failed", "operationId": "` + id + `"}` + "\n", 70},
		// The recovery owner's own Failure type is what a live recover surfaces.
		{"recovery refusal", nil, &recovery.Failure{Phase: "prepared", Code: "recovery_pair"},
			`{"phase": "prepared", "error": "recovery_pair", "operationId": "` + id + `"}` + "\n", 70},
		{"attempt unknown", nil, &recovery.Failure{Phase: "refused", Code: "recovery_attempt_unknown", Uncertain: true}, liveHelperUnknownLine, 79},
		{"internal recovery failure", nil, &recovery.Failure{Phase: "refused", Code: "internal", Internal: true}, liveHelperUnknownLine, 79},
		{"uncertain recovery refusal", nil, &recovery.Failure{Phase: "prepared", Code: "recovery_pair", Uncertain: true}, liveHelperUnknownLine, 79},
		{"typed-nil recovery failure", nil, (*recovery.Failure)(nil), liveHelperUnknownLine, 79},
		{"wrapped recovery refusal", nil, errors.Join(&recovery.Failure{Phase: "prepared", Code: "recovery_pair"}), liveHelperUnknownLine, 79},
		{"malformed recovery code", nil, &recovery.Failure{Phase: "prepared", Code: "Bad Code"}, liveHelperUnknownLine, 79},
		{"opaque error", nil, errors.New("recovery boom"), liveHelperUnknownLine, 79},
	} {
		t.Run(tc.name, func(t *testing.T) {
			f := newLiveHelperFixture(t, recoverWithRelaunch)
			f.execFn = func(context.Context, execution) (*capability.UpdaterResult, error) { return tc.result, tc.err }
			line, exit := f.entry()
			if exit != tc.exit || string(line) != tc.line {
				t.Fatalf("exit %d line %q, want %d %q", exit, line, tc.exit, tc.line)
			}
			if f.execCalls != 1 || len(f.frames) != 1 {
				t.Fatalf("exec %d frames %d", f.execCalls, len(f.frames))
			}
		})
	}
}

// recoverFakeRuntime is a scripted native runtime for the PRODUCTION recovery
// policy owner: it supplies observations only, so the failures it provokes are
// the real recovery.Failure values the live helper must classify.
type recoverFakeRuntime struct {
	phase    string
	phaseErr error
	entries  client.HelperRecoveryEntries
}

func (r recoverFakeRuntime) ReadPhase(context.Context) (string, error) { return r.phase, r.phaseErr }
func (r recoverFakeRuntime) Entries(context.Context) (client.HelperRecoveryEntries, error) {
	return r.entries, nil
}
func (recoverFakeRuntime) MatchesTree(context.Context, client.HelperRecoveryEntry, release.HelperBuild) (bool, error) {
	return false, nil
}
func (recoverFakeRuntime) VerifyTree(context.Context, client.HelperRecoveryEntry, release.HelperBuild) error {
	return nil
}
func (recoverFakeRuntime) Fence(context.Context) error { return nil }
func (recoverFakeRuntime) Rename(context.Context, client.HelperRecoveryEntry, client.HelperRecoveryEntry, release.HelperIdentity) error {
	return nil
}
func (recoverFakeRuntime) Exchange(context.Context, client.HelperRecoveryEntry, client.HelperRecoveryEntry, release.HelperIdentity, release.HelperIdentity) error {
	return nil
}
func (recoverFakeRuntime) WritePhase(context.Context, string) error { return nil }

// recoverFakeObservation is the read-only projection the Milestone's readiness
// inspects: one journal at the scripted phase for exactly this request.
type recoverFakeObservation struct {
	recoverFakeRuntime
	operation release.Operation
}

func (o recoverFakeObservation) ReadJournal(context.Context) (*release.JournalView, error) {
	return &release.JournalView{Value: &release.Journal{Operation: o.operation, Phase: o.phase}, Revision: "r1"}, nil
}

// recoverReady is the readiness seam running the REAL Milestone.Inspect, with the
// production recovery policy, over the scripted observation.
func recoverReady(f *liveHelperFixture, script recoverFakeRuntime) func(context.Context, capability.UpdaterMilestone, helper) (capability.UpdaterReadiness, error) {
	return func(ctx context.Context, m capability.UpdaterMilestone, h helper) (capability.UpdaterReadiness, error) {
		f.event("ready")
		f.readyCalls++
		operation, _ := operationOf(h.state.request)
		return m.Inspect(ctx, recoverFakeObservation{recoverFakeRuntime: script, operation: operation})
	}
}

// A clean Inspect refusal of the PRODUCTION recovery owner (a prepared journal
// whose only entry is the app) is one refused frame and exit 70 with the owner's
// own phase and code: the desktop is never told to quit, nothing waits and nothing
// executes. The owner's type is recovery.Failure, not the execution one.
func TestLiveHelperRecoverCleanInspectRefusalSendsOneRefusedFrame(t *testing.T) {
	f := newLiveHelperFixture(t, recoverWithRelaunch)
	deps := f.deps()
	deps.recovery = recovery.Policies{}
	script := recoverFakeRuntime{phase: "prepared", entries: client.HelperRecoveryEntries{App: client.HelperRecoveryEntrySnapshot{Present: true, Directory: true}}}
	deps.ready = recoverReady(f, script)
	line, exit := liveEntryLine(context.Background(), time.Now().Add(10*time.Second), deps)
	if exit != 70 || string(line) != refusalLine("prepared", "recovery_pair") {
		t.Fatalf("exit %d line %q events %v", exit, line, f.events)
	}
	if len(f.frames) != 1 || !bytes.Equal(f.frames[0], wantRefusedFrame(t, f.input, "recovery_pair")) {
		t.Fatalf("frames %q", f.frames)
	}
	for _, e := range []string{"confirm", "wait", "quit", "execute"} {
		if f.count(e) != 0 {
			t.Fatalf("refusal reached %s: %v", e, f.events)
		}
	}
}

// An uncertain or internal Inspect failure of the same owner is NOT a refusal:
// no frame, exit 79.
func TestLiveHelperRecoverUncertainInspectFailureStaysUnknown(t *testing.T) {
	f := newLiveHelperFixture(t, recoverWithRelaunch)
	deps := f.deps()
	deps.recovery = recovery.Policies{}
	script := recoverFakeRuntime{phase: "prepared", phaseErr: errors.New("journal read boom")}
	// Precondition: the owner itself classifies this as internal.
	service, err := recovery.ObserveCaptured(context.Background(), release.HelperRequest{Action: "recover"}, recoverFakeObservation{recoverFakeRuntime: script})
	var owned *recovery.Failure
	if err != nil || !errors.As(inspectRecovery(service), &owned) || !(owned.Internal || owned.Uncertain) {
		t.Fatal("the owner no longer classifies an opaque read failure as internal", owned)
	}
	deps.ready = recoverReady(f, script)
	line, exit := liveEntryLine(context.Background(), time.Now().Add(10*time.Second), deps)
	if exit != 79 || len(f.frames) != 0 {
		t.Fatalf("exit %d line %q frames %d", exit, line, len(f.frames))
	}
}

// A clean Reconcile refusal AFTER the waiting_for_exit frame: the production owner
// refuses (app absent, prepared), the exit is 70 with its phase and code, and no
// second frame is written.
func TestLiveHelperRecoverCleanReconcileRefusalAfterTheFrame(t *testing.T) {
	f := newLiveHelperFixture(t, recoverWithRelaunch)
	f.execFn = func(ctx context.Context, in execution) (*capability.UpdaterResult, error) {
		service, err := recovery.Policies{}.Bind(ctx, in.request, recoverFakeRuntime{phase: "prepared"})
		if err != nil {
			return nil, err
		}
		_, err = service.Reconcile(ctx)
		return nil, err
	}
	line, exit := f.entry()
	want := `{"phase": "prepared", "error": "predecessor_missing", "operationId": "` + closedHelperEntryTestID + `"}` + "\n"
	if exit != 70 || string(line) != want {
		t.Fatalf("exit %d line %q", exit, line)
	}
	if f.execCalls != 1 || len(f.frames) != 1 {
		t.Fatalf("exec %d frames %d: a refusal after the frame must send no second frame", f.execCalls, len(f.frames))
	}
}

// An uncertain Reconcile failure of the production owner stays unknown.
func TestLiveHelperRecoverUncertainReconcileFailureStaysUnknown(t *testing.T) {
	f := newLiveHelperFixture(t, recoverWithRelaunch)
	f.execFn = func(ctx context.Context, in execution) (*capability.UpdaterResult, error) {
		service, err := recovery.Policies{}.Bind(ctx, in.request, recoverFakeRuntime{phaseErr: errors.New("journal read boom")})
		if err != nil {
			return nil, err
		}
		_, err = service.Reconcile(ctx)
		var owned *recovery.Failure
		if !errors.As(err, &owned) || !(owned.Internal || owned.Uncertain) {
			t.Error("the owner no longer classifies an opaque read failure as internal", err)
		}
		return nil, err
	}
	line, exit := f.entry()
	if exit != 79 || string(line) != liveHelperUnknownLine || len(f.frames) != 1 {
		t.Fatalf("exit %d line %q frames %d", exit, line, len(f.frames))
	}
}

// The recovery policy owner is attached to a recover Milestone ONLY; apply and
// rollback keep the policy-free Milestone.
func TestLiveHelperAttachesTheRecoveryPolicyOnlyForRecover(t *testing.T) {
	sentinel := recovery.Policies{}
	for _, tc := range []struct {
		action   string
		relaunch bool
		policies int
	}{
		{"recover", true, 1},
		{"apply", false, 0},
		{"apply", true, 0},
		{"rollback", false, 0},
		{"rollback", true, 0},
	} {
		t.Run(tc.action+map[bool]string{false: "", true: "-relaunch"}[tc.relaunch], func(t *testing.T) {
			var seen []capability.HelperRecoveryPolicies
			var action string
			f := newLiveHelperFixture(t, func(r map[string]any) { r["action"], r["relaunch"] = tc.action, tc.relaunch })
			deps := f.deps()
			deps.recovery = sentinel
			deps.milestone = func(ctx context.Context, r release.HelperRequest, policies ...capability.HelperRecoveryPolicies) (capability.UpdaterMilestone, error) {
				action, seen = r.Action, policies
				return executionapp.Milestones{}.New(ctx, r, policies...)
			}
			if _, exit := liveEntryLine(context.Background(), time.Now().Add(10*time.Second), deps); exit != 0 {
				t.Fatalf("exit %d: %v", exit, f.events)
			}
			if action != tc.action || len(seen) != tc.policies {
				t.Fatalf("%s: milestone built with %d policies", action, len(seen))
			}
			if tc.policies == 1 && seen[0] != sentinel {
				t.Fatal("the recover Milestone did not receive the composed policy owner")
			}
		})
	}
}

// The recover execution carries the relaunch capabilities, and the hint it builds
// names action "recover" with phase "completed" for this helper (the Python
// recover hint, update_helper.py:1388).
func TestLiveHelperRecoverHintNamesTheRecoverAction(t *testing.T) {
	var seen execution
	f := newLiveHelperFixture(t, recoverWithRelaunch)
	f.execFn = func(_ context.Context, in execution) (*capability.UpdaterResult, error) {
		seen = in
		return &capability.UpdaterResult{Phase: "completed"}, nil
	}
	deps := f.deps()
	deps.measure = func(context.Context, time.Time) (release.HelperSelfIdentity, error) {
		return release.HelperSelfIdentity{PID: int64(os.Getpid()), ProcessStart: "declared fixture birth"}, nil
	}
	if _, exit := liveEntryLine(context.Background(), time.Now().Add(10*time.Second), deps); exit != 0 {
		t.Fatal("exit", exit)
	}
	if seen.relaunch == nil || seen.relaunch.arguments == nil || seen.relaunch.measure == nil {
		t.Fatal("a recover relaunch received no launch capabilities", seen.relaunch)
	}
	arguments, err := seen.relaunch.arguments(context.Background(), release.HelperSelfIdentity{PID: 4321, ProcessStart: "helper birth"})
	if err != nil || len(arguments) != 5 {
		t.Fatal("arguments", arguments, err)
	}
	const prefix = "--farol-installed-update-relaunch="
	var hint struct{ OperationID, Action, Phase string }
	if !strings.HasPrefix(arguments[4], prefix) || json.Unmarshal([]byte(strings.TrimPrefix(arguments[4], prefix)), &hint) != nil ||
		hint.OperationID != closedHelperEntryTestID || hint.Action != "recover" || hint.Phase != "completed" {
		t.Fatalf("hint %q", arguments[4])
	}
}

// The adapter is the ORIGINAL recovery owner and never a typed-nil interface.
type recoveryObservationStub struct {
	client.HelperRecoveryObservation
}

func TestHelperRecoveryPoliciesAdaptTheOriginalOwner(t *testing.T) {
	request := release.HelperRequest{Action: "recover", Relaunch: true}
	inspection, err := recovery.Policies{}.Observe(context.Background(), request, recoveryObservationStub{})
	if err != nil || inspection == nil {
		t.Fatal("observation owner not bound", inspection, err)
	}
	if got, err := (recovery.Policies{}).Observe(context.Background(), request, nil); err == nil || got != nil {
		t.Fatal("a missing observation produced a policy", got, err)
	}
	if got, err := (recovery.Policies{}).Bind(context.Background(), request, nil); err == nil || got != nil {
		t.Fatal("a missing runtime produced a policy", got, err)
	}
}

// Deterministic witnesses for the live helper's relaunch composition. Every
// owner is a private symbolic seam: they prove acceptance, wiring and terminal
// mapping. The launch itself (journal order, argv, the pre-launch image and
// binding checks, and the zero and nonzero open outcomes) is exercised in
// apps/engine/modules/release/infra/native/execution: deterministic Milestone relaunch tests
// and the FAROL_RELAUNCH_NATIVE=1 lane, which replaces open.

const liveRelaunchHome = "/disposable-fixture-home" // closedHelperRequestFixture's home

func TestLiveHelperAcceptsRelaunchForApplyAndRollback(t *testing.T) {
	for _, tc := range []struct{ action, phase string }{
		{"apply", "completed"},
		{"rollback", "rolled_back"},
	} {
		t.Run(tc.action, func(t *testing.T) {
			f := newLiveHelperFixture(t, func(r map[string]any) { r["action"], r["relaunch"] = tc.action, true })
			f.execFn = func(context.Context, execution) (*capability.UpdaterResult, error) {
				return &capability.UpdaterResult{Phase: tc.phase}, nil
			}
			line, exit := f.entry()
			if want := `{"phase": "` + tc.phase + `", "operationId": "` + closedHelperEntryTestID + `"}` + "\n"; exit != 0 || string(line) != want {
				t.Fatalf("exit %d line %q events %v", exit, line, f.events)
			}
			liveHelperSequence(t, f.events,
				"take", "read", "open", "with-files", "admission", "acquire", "capture", "ready", "confirm", "emit", "wait", "quit", "execute")
			if !f.captured.Relaunch || f.execCalls != 1 || len(f.frames) != 1 {
				t.Fatalf("relaunch request not carried: relaunch %v exec %d frames %d", f.captured.Relaunch, f.execCalls, len(f.frames))
			}
			f.closedOnce(t)
		})
	}
}

// The live execution receives the relaunch capabilities only when the request
// asked for them; the closed helper never does.
func TestLiveHelperWiresRelaunchCapabilitiesOnlyForARelaunchRequest(t *testing.T) {
	run := func(t *testing.T, relaunch bool) execution {
		t.Helper()
		var seen execution
		f := newLiveHelperFixture(t, func(r map[string]any) { r["relaunch"] = relaunch })
		f.execFn = func(_ context.Context, in execution) (*capability.UpdaterResult, error) {
			seen = in
			return &capability.UpdaterResult{Phase: "verified"}, nil
		}
		deps := f.deps()
		deps.measure = func(_ context.Context, until time.Time) (release.HelperSelfIdentity, error) {
			if until.IsZero() {
				t.Error("measurement lost its bound")
			}
			return release.HelperSelfIdentity{PID: int64(os.Getpid()), ProcessStart: "declared fixture birth"}, nil
		}
		if _, exit := liveEntryLine(context.Background(), time.Now().Add(10*time.Second), deps); exit != 0 {
			t.Fatal("exit", exit)
		}
		return seen
	}
	t.Run("relaunch false", func(t *testing.T) {
		if run(t, false).relaunch != nil {
			t.Fatal("a request without relaunch received launch capabilities")
		}
	})
	t.Run("relaunch true", func(t *testing.T) {
		in := run(t, true)
		if in.relaunch == nil || in.relaunch.arguments == nil || in.relaunch.measure == nil {
			t.Fatal("a relaunch request received no launch capabilities", in.relaunch)
		}
		self, err := in.relaunch.measure(context.Background(), time.Now().Add(time.Second))
		if err != nil || self.PID != int64(os.Getpid()) || self.ProcessStart != "declared fixture birth" {
			t.Fatal("the composed measurement is not the dependency", self, err)
		}
	})
	t.Run("measure unwired", func(t *testing.T) {
		// A live execution whose composition supplies no measurement carries none:
		// the runtime then refuses with launch_helper_identity.
		var seen execution
		f := newLiveHelperFixture(t, func(r map[string]any) { r["relaunch"] = true })
		f.execFn = func(_ context.Context, in execution) (*capability.UpdaterResult, error) {
			seen = in
			return &capability.UpdaterResult{Phase: "verified"}, nil
		}
		if _, exit := f.entry(); exit != 0 || seen.relaunch == nil || seen.relaunch.measure != nil {
			t.Fatal("an unwired measurement was invented", exit, seen.relaunch)
		}
	})
}

// The composed arguments are the protocol owner's, bound to this request: the
// owner slot for a legacy install, the shared Applications slot for a shared one, and
// always phase "completed" with this helper's pid and process start.
func TestLiveHelperRelaunchArgumentsAreTheProtocolOwners(t *testing.T) {
	self := release.HelperSelfIdentity{PID: 4321, ProcessStart: "helper birth"}
	for _, tc := range []struct {
		name     string
		location string
		app      string
	}{
		{"legacy", "legacy", liveRelaunchHome + "/Applications/Farol.app"},
		{"shared", "shared", "/Applications/Farol.app"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var seen execution
			f := newLiveHelperFixture(t, func(r map[string]any) { r["relaunch"], r["installLocation"] = true, tc.location })
			f.execFn = func(_ context.Context, in execution) (*capability.UpdaterResult, error) {
				seen = in
				return &capability.UpdaterResult{Phase: "verified"}, nil
			}
			if _, exit := f.entry(); exit != 0 || seen.relaunch == nil {
				t.Fatal("exit", exit)
			}
			arguments, err := seen.relaunch.arguments(context.Background(), self)
			if err != nil || len(arguments) != 5 {
				t.Fatal("arguments", arguments, err)
			}
			if !reflect.DeepEqual(arguments[:4], []string{"/usr/bin/open", "-a", tc.app, "--args"}) {
				t.Fatalf("argv %q", arguments)
			}
			const prefix = "--farol-installed-update-relaunch="
			if !strings.HasPrefix(arguments[4], prefix) {
				t.Fatal("hint argument", arguments[4])
			}
			var hint struct {
				OperationID string `json:"operationId"`
				Action      string `json:"action"`
				Phase       string `json:"phase"`
				BuildID     string `json:"buildId"`
				Helper      struct {
					PID          int64  `json:"pid"`
					ProcessStart string `json:"processStart"`
				} `json:"helper"`
			}
			if err := json.Unmarshal([]byte(strings.TrimPrefix(arguments[4], prefix)), &hint); err != nil {
				t.Fatal(err)
			}
			if hint.OperationID != strings.Repeat("1", 32) || hint.Action != "apply" || hint.Phase != "completed" ||
				hint.BuildID != strings.Repeat("5", 64) || hint.Helper.PID != 4321 || hint.Helper.ProcessStart != "helper birth" {
				t.Fatalf("hint %+v", hint)
			}
		})
	}
}

// Terminal mapping for the relaunch results. The desktop reads no stdout after
// it quits; the line and exit are the helper's own contract.
func TestLiveHelperRelaunchTerminalMapping(t *testing.T) {
	id := closedHelperEntryTestID
	for _, tc := range []struct {
		name   string
		result *capability.UpdaterResult
		err    error
		line   string
		exit   int
	}{
		{"completed", &capability.UpdaterResult{Phase: "completed"}, nil,
			`{"phase": "completed", "operationId": "` + id + `"}` + "\n", 0},
		{"clean launch_failed", &capability.UpdaterResult{Phase: "launch_requested", Code: "launch_failed"}, nil,
			`{"phase": "launch_requested", "error": "launch_failed", "operationId": "` + id + `"}` + "\n", 70},
		{"launch_failed as a failure", nil, &executionapp.Failure{Phase: "launch_requested", Code: "launch_failed"},
			`{"phase": "launch_requested", "error": "launch_failed", "operationId": "` + id + `"}` + "\n", 70},
		{"unknown open outcome stays unknown", nil, &executionapp.Failure{Phase: "launch_requested", Code: "launch_failed", Uncertain: true},
			liveHelperUnknownLine, 79},
		{"unclassified launch error stays unknown", nil, errors.Join(errors.New("open outcome unknown"), &executionapp.Failure{Phase: "launch_requested", Code: "launch_unavailable"}),
			liveHelperUnknownLine, 79},
	} {
		t.Run(tc.name, func(t *testing.T) {
			f := newLiveHelperFixture(t, func(r map[string]any) { r["relaunch"] = true })
			f.execFn = func(context.Context, execution) (*capability.UpdaterResult, error) { return tc.result, tc.err }
			line, exit := f.entry()
			if exit != tc.exit || string(line) != tc.line {
				t.Fatalf("exit %d line %q, want %d %q", exit, line, tc.exit, tc.line)
			}
		})
	}
}

// The live composition logs its start, the frame, the observed exit, the
// execution recheck and, when its callback scope fails, one final failure
// record with the code of the first classified cause. A clean execution
// refusal settles the scope and writes no failure record.
func TestReleaseHelperLogLiveOrder(t *testing.T) {
	recheck := 0
	probe := newLiveHelperFixture(t)
	probe.execFn = func(context.Context, execution) (*capability.UpdaterResult, error) {
		recheck = probe.checks
		return &capability.UpdaterResult{Phase: "verified"}, nil
	}
	if _, exit := probe.entry(); exit != 0 || recheck == 0 {
		t.Fatal("control run", exit, recheck)
	}
	started := []string{"starting:", "waiting_for_exit:", "predecessor_exited:", "execution_recheck_started:"}
	for _, tc := range []struct {
		name string
		set  func(*liveHelperFixture, *liveDependencies)
		want []string
	}{
		{"success", func(*liveHelperFixture, *liveDependencies) {}, append(started, "execution_recheck_completed:")},
		{"routes-before-callback", func(f *liveHelperFixture, _ *liveDependencies) {
			f.routesPreErr = &route.Error{Code: route.CodeChanged}
		}, nil},
		{"admission", func(f *liveHelperFixture, d *liveDependencies) {
			d.admission = func(client.UpdaterFiles, release.HelperRequest, []byte, time.Time) (client.UpdaterLiveAdmission, error) {
				return nil, errors.New("private")
			}
		}, []string{"starting:", "failed:helper_failed"}},
		{"identity-refusal", func(f *liveHelperFixture, _ *liveDependencies) {
			f.confirmErr = &wait.Failure{Code: "process_reused"}
		}, []string{"starting:", "failed:helper_failed"}},
		{"readiness-refusal", func(f *liveHelperFixture, _ *liveDependencies) {
			f.readyErr = &executionapp.Failure{Phase: "refused", Code: "operation_exists"}
		}, []string{"starting:", "failed:helper_failed"}},
		{"readiness-uncertain", func(f *liveHelperFixture, _ *liveDependencies) {
			f.readyErr = &executionapp.Failure{Phase: "refused", Code: "operation_exists", Uncertain: true}
		}, []string{"starting:", "failed:operation_exists"}},
		{"wait", func(f *liveHelperFixture, _ *liveDependencies) {
			f.waitErr = &wait.Failure{Code: "process_running"}
		}, []string{"starting:", "waiting_for_exit:", "failed:helper_failed"}},
		{"quit", func(f *liveHelperFixture, _ *liveDependencies) { f.quitErr = errors.New("private") }, []string{"starting:", "waiting_for_exit:", "failed:helper_failed"}},
		{"post-quit-fence", func(f *liveHelperFixture, _ *liveDependencies) {
			f.failCheck, f.checkErr = 5, errors.New("private")
		}, []string{"starting:", "waiting_for_exit:", "failed:helper_failed"}},
		{"recheck", func(f *liveHelperFixture, _ *liveDependencies) {
			f.failCheck, f.checkErr = recheck, &executionapp.Failure{Phase: "refused", Code: "lease_changed"}
		}, append(started, "execution_recheck_failed:lease_changed", "failed:lease_changed")},
		{"execution-clean-refusal", func(f *liveHelperFixture, _ *liveDependencies) {
			f.execFn = func(context.Context, execution) (*capability.UpdaterResult, error) {
				return nil, &executionapp.Failure{Phase: "prepared", Code: "staged_changed"}
			}
		}, append(started, "execution_recheck_completed:")},
		{"execution-uncertain", func(f *liveHelperFixture, _ *liveDependencies) {
			f.execFn = func(context.Context, execution) (*capability.UpdaterResult, error) {
				return nil, &executionapp.Failure{Phase: "new_installed", Code: "move_uncertain", Uncertain: true}
			}
		}, append(started, "execution_recheck_completed:", "failed:move_uncertain")},
		{"execution-native", func(f *liveHelperFixture, _ *liveDependencies) {
			f.execFn = func(context.Context, execution) (*capability.UpdaterResult, error) {
				return nil, &release.HelperRecoveryFailure{Phase: "refused", Code: "digest"}
			}
		}, append(started, "execution_recheck_completed:", "failed:digest")},
		{"final-fence", func(f *liveHelperFixture, _ *liveDependencies) {
			f.failCheck, f.checkErr = recheck+2, errors.New("private")
		}, append(started, "execution_recheck_completed:", "failed:helper_failed")},
	} {
		t.Run(tc.name, func(t *testing.T) {
			files := &recordFiles{}
			f := newLiveHelperFixture(t)
			f.routesFiles = files
			deps := f.deps()
			tc.set(f, &deps)
			liveEntryLine(context.Background(), time.Now().Add(10*time.Second), deps)
			requireRecords(t, files, tc.want...)
		})
	}
}

func inspectRecovery(service *recovery.Service) error {
	_, err := service.Inspect(context.Background(), recovery.InspectQuery{})
	return err
}
