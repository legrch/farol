package boot

import (
	"bytes"
	"context"
	"errors"
	"os"
	"strings"
	"testing"
	"time"

	releaseport "github.com/legrch/farol/modules/release/app/port"
	executionapp "github.com/legrch/farol/modules/release/app/services/execution"
	"github.com/legrch/farol/modules/release/app/services/helperrecovery"
	"github.com/legrch/farol/modules/release/app/services/processwait"
	"golang.org/x/sys/unix"
)

// These witnesses use the same private symbolic seams as the closed helper unit
// tests. They never wrap descriptors 3-6 of the test process and never reach a
// native owner; the native lane exercises the real compiled entry.

const closedHelperEntryTestID = "11111111111111111111111111111111"

func closedHelperEntryRun(t *testing.T, f *closedHelperFixture) ([]byte, int) {
	t.Helper()
	return closedHelperEntry(context.Background(), closedHelperFiles{}, time.Now().Add(10*time.Second), f.deps())
}

func TestClosedHelperEntryRefusesExtraArguments(t *testing.T) {
	for _, args := range [][]string{{"x"}, {""}, {"--build-id", "x"}, {"closed"}} {
		var out, diag bytes.Buffer
		if code := runClosedReleaseHelper(args, &out, &diag); code != 2 || out.Len() != 0 || !strings.Contains(diag.String(), closedReleaseHelperCommand) {
			t.Fatal("extra argv was not refused before any descriptor or stdout use", args, code, out.String(), diag.String())
		}
		out.Reset()
		diag.Reset()
		if code := Run(append([]string{closedReleaseHelperCommand}, args...), nil, nopWriteCloser{&out}, &diag); code != 2 || out.Len() != 0 {
			t.Fatal("dispatcher accepted extra argv", args, code)
		}
	}
}

type nopWriteCloser struct{ *bytes.Buffer }

func (nopWriteCloser) Close() error { return nil }

func TestClosedHelperEntrySuccessWritesVerifiedLine(t *testing.T) {
	for _, action := range []string{"apply", "rollback"} {
		t.Run(action, func(t *testing.T) {
			f := newClosedHelperFixture(t)
			phase := map[string]string{"apply": "verified", "rollback": "rolled_back"}[action]
			f.execFn = func(context.Context, closedHelperExecution) (*executionapp.Result, error) {
				return &executionapp.Result{Phase: phase}, nil
			}
			line, exit := closedHelperEntryRun(t, f)
			want := `{"phase": "` + phase + `", "operationId": "` + closedHelperEntryTestID + `"}` + "\n"
			if exit != 0 || string(line) != want || f.execCalls != 1 || len(f.frames) != 1 {
				t.Fatalf("exit %d line %q exec %d frames %d", exit, line, f.execCalls, len(f.frames))
			}
			closedHelperClosedOnce(t, f)
		})
	}
}

func TestClosedHelperEntryCleanRefusalIsSeventy(t *testing.T) {
	f := newClosedHelperFixture(t)
	f.execFn = func(context.Context, closedHelperExecution) (*executionapp.Result, error) {
		return nil, &executionapp.Failure{Phase: "prepared", Code: "staged_changed"}
	}
	line, exit := closedHelperEntryRun(t, f)
	want := `{"phase": "prepared", "error": "staged_changed", "operationId": "` + closedHelperEntryTestID + `"}` + "\n"
	if exit != 70 || string(line) != want || f.execCalls != 1 {
		t.Fatalf("exit %d line %q", exit, line)
	}
	closedHelperClosedOnce(t, f)
}

func TestClosedHelperEntryResultCodeIsRefusal(t *testing.T) {
	f := newClosedHelperFixture(t)
	f.execFn = func(context.Context, closedHelperExecution) (*executionapp.Result, error) {
		return &executionapp.Result{Phase: "rolled_back", Code: "target_unverified"}, nil
	}
	line, exit := closedHelperEntryRun(t, f)
	want := `{"phase": "rolled_back", "error": "target_unverified", "operationId": "` + closedHelperEntryTestID + `"}` + "\n"
	if exit != 70 || string(line) != want {
		t.Fatalf("exit %d line %q", exit, line)
	}
}

func TestClosedHelperEntryUnknownFailuresAreSeventyNine(t *testing.T) {
	unknown := `{"phase": "unknown", "error": "internal", "operationId": "` + closedHelperEntryTestID + `"}` + "\n"
	for name, fn := range map[string]func(context.Context, closedHelperExecution) (*executionapp.Result, error){
		"uncertain": func(context.Context, closedHelperExecution) (*executionapp.Result, error) {
			return nil, &executionapp.Failure{Phase: "new_installed", Code: "x", Uncertain: true}
		},
		"internal": func(context.Context, closedHelperExecution) (*executionapp.Result, error) {
			return nil, &executionapp.Failure{Phase: "new_installed", Code: "x", Internal: true}
		},
		"foreign": func(context.Context, closedHelperExecution) (*executionapp.Result, error) {
			return nil, errors.New("foreign")
		},
		"wrapped": func(context.Context, closedHelperExecution) (*executionapp.Result, error) {
			return nil, errors.Join(&executionapp.Failure{Phase: "prepared", Code: "staged_changed"})
		},
		"panic": func(context.Context, closedHelperExecution) (*executionapp.Result, error) {
			panic("executor")
		},
		"nil-result": func(context.Context, closedHelperExecution) (*executionapp.Result, error) {
			return nil, nil
		},
	} {
		t.Run(name, func(t *testing.T) {
			f := newClosedHelperFixture(t)
			f.execFn = fn
			line, exit := closedHelperEntryRun(t, f)
			if exit != 79 || string(line) != unknown || f.execCalls != 1 {
				t.Fatalf("exit %d line %q", exit, line)
			}
			closedHelperClosedOnce(t, f)
		})
	}
}

// A failed custody fence after Execute returned success must govern the result.
func TestClosedHelperEntryOuterErrorGovernsSuccess(t *testing.T) {
	probe := newClosedHelperFixture(t)
	if _, exit := closedHelperEntryRun(t, probe); exit != 0 {
		t.Fatal("control run failed")
	}
	f := newClosedHelperFixture(t)
	f.checkErr = errors.New("custody lost")
	f.failCheck = probe.checks // The final fence, after the callback returned.
	line, exit := closedHelperEntryRun(t, f)
	want := `{"phase": "unknown", "error": "internal", "operationId": "` + closedHelperEntryTestID + `"}` + "\n"
	if exit != 79 || string(line) != want || f.execCalls != 1 {
		t.Fatalf("exit %d line %q exec %d", exit, line, f.execCalls)
	}
}

// A clean pre-ACK refusal sends the one refused frame (as Python does) and never
// executes or takes the update lock; the full matrix is releasehelperrefusal_test.go.
func TestClosedHelperEntryPreACKRefusal(t *testing.T) {
	f := newClosedHelperFixture(t)
	f.readyErr = &executionapp.Failure{Phase: "prepared", Code: "staged_changed"}
	line, exit := closedHelperEntryRun(t, f)
	want := `{"phase": "prepared", "error": "staged_changed", "operationId": "` + closedHelperEntryTestID + `"}` + "\n"
	if exit != 70 || string(line) != want || len(f.frames) != 1 || f.execCalls != 0 || f.acquired != 0 {
		t.Fatalf("exit %d line %q frames %d exec %d", exit, line, len(f.frames), f.execCalls)
	}
}

// A refusal before the request is parsed has no usable operation ID.
func TestClosedHelperEntryRefusalBeforeRequestOmitsID(t *testing.T) {
	f := newClosedHelperFixture(t)
	f.input = []byte("{}")
	line, exit := closedHelperEntryRun(t, f)
	if exit != 79 || string(line) != "{\"phase\": \"unknown\", \"error\": \"internal\"}\n" || len(f.frames) != 0 || f.execCalls != 0 {
		t.Fatalf("exit %d line %q", exit, line)
	}
}

func TestClosedHelperEntryRelaunchIsRefusedBeforeACK(t *testing.T) {
	f := newClosedHelperFixture(t)
	f.input = bytes.Replace(f.input, []byte(`"relaunch":false`), []byte(`"relaunch":true`), 1)
	if !bytes.Contains(f.input, []byte(`"relaunch":true`)) {
		t.Fatal("fixture relaunch flag not replaced")
	}
	line, exit := closedHelperEntryRun(t, f)
	if exit != 79 || len(f.frames) != 0 || f.execCalls != 0 || f.readyCalls != 0 || closedHelperHas(f.events, "open") {
		t.Fatalf("relaunch reached IO: exit %d line %q events %v", exit, line, f.events)
	}
}

func TestClosedHelperEntryPanicIsSeventyNine(t *testing.T) {
	f := newClosedHelperFixture(t)
	deps := f.deps()
	deps.take = func(closedHelperFiles) (closedHelperInput, closedHelperChannels, error) { panic("take") }
	line, exit := closedHelperEntry(context.Background(), closedHelperFiles{}, time.Now().Add(time.Second), deps)
	if exit != 79 || string(line) != "{\"phase\": \"unknown\", \"error\": \"internal\"}\n" {
		t.Fatalf("exit %d line %q", exit, line)
	}
}

func TestClosedHelperEntryMissingReadyIsUnknown(t *testing.T) {
	f := newClosedHelperFixture(t)
	deps := f.deps()
	deps.ready = nil
	_, exit := closedHelperEntry(context.Background(), closedHelperFiles{}, time.Now().Add(time.Second), deps)
	if exit != 79 || len(f.frames) != 0 {
		t.Fatal("nil readiness seam reached the ACK", exit)
	}
}

func TestWriteClosedHelperTerminalIsOneNonBlockingWrite(t *testing.T) {
	var fds [2]int
	if err := unix.Pipe(fds[:]); err != nil {
		t.Fatal(err)
	}
	read, write := os.NewFile(uintptr(fds[0]), "r"), os.NewFile(uintptr(fds[1]), "w")
	defer read.Close()
	defer write.Close()
	line := []byte("{\"phase\": \"verified\"}\n")
	writeClosedHelperTerminal(write, line)
	got := make([]byte, 64)
	n, err := read.Read(got)
	if err != nil || !bytes.Equal(got[:n], line) {
		t.Fatal("line not delivered once", n, err)
	}
	flags, err := unix.FcntlInt(uintptr(fds[1]), unix.F_GETFL, 0)
	if err != nil || flags&unix.O_NONBLOCK == 0 {
		t.Fatal("terminal write did not use non-blocking semantics", flags, err)
	}
	// A full pipe must neither block nor retry: the line is dropped.
	filler := bytes.Repeat([]byte{'x'}, 4096)
	for {
		if _, err := unix.Write(fds[1], filler); err != nil {
			break
		}
	}
	done := make(chan struct{})
	go func() { writeClosedHelperTerminal(write, line); close(done) }()
	select {
	case <-done:
	case <-time.After(2 * time.Second):
		t.Fatal("terminal write blocked on a full pipe")
	}
}

func TestWriteClosedHelperTerminalIgnoresVanishedObserver(t *testing.T) {
	var fds [2]int
	if err := unix.Pipe(fds[:]); err != nil {
		t.Fatal(err)
	}
	if err := unix.Close(fds[0]); err != nil {
		t.Fatal(err)
	}
	write := os.NewFile(uintptr(fds[1]), "w")
	defer write.Close()
	writeClosedHelperTerminal(write, []byte("{}\n")) // EPIPE must neither panic nor kill the process.
}

// The desktop's waits before execution all spend the one original bound: the
// launcher's readiness ceiling, then the helper's wait for the predecessor or
// the continuation frame (the request admits at most 120 seconds). A bound that
// only covers those waits starves the staged copy, promotion and relaunch.
func TestHelperEntryBudgetCoversEveryDesktopWaitPlusExecution(t *testing.T) {
	const (
		desktopReadinessCeiling = 300 * time.Second // installed-update-helper.ts readinessTimeoutMs
		requestWaitCeiling      = 120 * time.Second // helperinput waitSeconds
		executionFloor          = 120 * time.Second
	)
	if closedHelperEntryBudget < desktopReadinessCeiling+requestWaitCeiling+executionFloor {
		t.Fatalf("entry budget %s starves execution after maximal desktop waits", closedHelperEntryBudget)
	}
	// Both entries share the same absolute bound, captured before any argument or
	// descriptor use and never restarted.
	before := time.Now()
	var out, diag bytes.Buffer
	if code := runLiveReleaseHelper([]string{"x"}, &out, &diag); code != 2 || out.Len() != 0 {
		t.Fatal("live entry did not refuse extra argv", code)
	}
	if time.Since(before) > time.Second {
		t.Fatal("refusal waited on the budget")
	}
}

// oneShotEvents are the seam events each entry reaches at most once. Only the
// custody fence ("check") repeats by design; every other step is one attempt,
// including after its own or a later failure.
var oneShotEvents = []string{"take", "read", "borrow", "open", "with-files", "admission", "acquire", "capture", "ready", "confirm", "emit", "continue", "wait", "quit", "callback", "execute", "milestone", "admission-close", "routes-close", "channels-close", "input-close"}

func requireOneAttempt(t *testing.T, events []string, frames, exit int) {
	t.Helper()
	for _, e := range oneShotEvents {
		n := 0
		for _, got := range events {
			if got == e {
				n++
			}
		}
		if n > 1 {
			t.Fatalf("%s attempted %d times: %v", e, n, events)
		}
	}
	if frames > 1 {
		t.Fatalf("%d frames written, at most one is permitted", frames)
	}
	if exit != 0 && exit != 70 && exit != 79 {
		t.Fatalf("exit %d outside the helper contract", exit)
	}
}

// Exactly one attempt: no step of either entry is repeated after any failure,
// whether before the frame, after it, in execution or in cleanup.
func TestHelperEntryMakesExactlyOneAttempt(t *testing.T) {
	boom := errors.New("private one-shot failure")
	clean := &executionapp.Failure{Phase: "refused", Code: "operation_exists"}
	probe := newClosedHelperFixture(t)
	if _, exit := closedHelperEntryRun(t, probe); exit != 0 {
		t.Fatal("control run", exit)
	}
	closedFinal := probe.checks
	t.Run("closed", func(t *testing.T) {
		for name, set := range map[string]func(*closedHelperFixture, *closedHelperDependencies){
			"success": func(*closedHelperFixture, *closedHelperDependencies) {},
			"take": func(f *closedHelperFixture, d *closedHelperDependencies) {
				take := d.take
				d.take = func(files closedHelperFiles) (closedHelperInput, closedHelperChannels, error) {
					i, c, _ := take(files)
					return i, c, boom
				}
			},
			"read":         func(f *closedHelperFixture, _ *closedHelperDependencies) { f.inputErr = boom },
			"routes":       func(f *closedHelperFixture, _ *closedHelperDependencies) { f.routesPreErr = boom },
			"first-fence":  func(f *closedHelperFixture, _ *closedHelperDependencies) { f.failCheck, f.checkErr = 1, boom },
			"ready-opaque": func(f *closedHelperFixture, _ *closedHelperDependencies) { f.readyErr = boom },
			"ready-clean":  func(f *closedHelperFixture, _ *closedHelperDependencies) { f.readyErr = clean },
			"ready-clean-frame-fails": func(f *closedHelperFixture, _ *closedHelperDependencies) {
				f.readyErr, f.emitErr = clean, boom
			},
			"emit":           func(f *closedHelperFixture, _ *closedHelperDependencies) { f.emitErr = boom },
			"continuation":   func(f *closedHelperFixture, _ *closedHelperDependencies) { f.continueErr = boom },
			"mismatch":       func(f *closedHelperFixture, _ *closedHelperDependencies) { f.continuation = []byte("{}") },
			"update-lock":    func(f *closedHelperFixture, _ *closedHelperDependencies) { f.acquireErr = boom },
			"post-ack-fence": func(f *closedHelperFixture, _ *closedHelperDependencies) { f.failCheck, f.checkErr = 3, boom },
			"execute-clean": func(f *closedHelperFixture, _ *closedHelperDependencies) {
				f.execFn = func(context.Context, closedHelperExecution) (*executionapp.Result, error) { return nil, clean }
			},
			"execute-uncertain": func(f *closedHelperFixture, _ *closedHelperDependencies) {
				f.execFn = func(context.Context, closedHelperExecution) (*executionapp.Result, error) {
					return nil, &executionapp.Failure{Phase: "new_installed", Code: "move_uncertain", Uncertain: true}
				}
			},
			"execute-opaque": func(f *closedHelperFixture, _ *closedHelperDependencies) {
				f.execFn = func(context.Context, closedHelperExecution) (*executionapp.Result, error) { return nil, boom }
			},
			"execute-panic": func(f *closedHelperFixture, _ *closedHelperDependencies) {
				f.execFn = func(context.Context, closedHelperExecution) (*executionapp.Result, error) { panic("execute") }
			},
			"execute-nil": func(f *closedHelperFixture, _ *closedHelperDependencies) {
				f.execFn = func(context.Context, closedHelperExecution) (*executionapp.Result, error) { return nil, nil }
			},
			"final-fence": func(f *closedHelperFixture, _ *closedHelperDependencies) { f.failCheck, f.checkErr = closedFinal, boom },
			"cleanup": func(f *closedHelperFixture, _ *closedHelperDependencies) {
				f.channelClose, f.admissionClose = boom, boom
			},
			"routes-close": func(f *closedHelperFixture, _ *closedHelperDependencies) { f.routeClose = boom },
			"open-opaque": func(f *closedHelperFixture, d *closedHelperDependencies) {
				d.open = func(context.Context, releaseport.HelperRequest, time.Time) (closedHelperRoutes, error) {
					f.event("open")
					return nil, boom
				}
			},
		} {
			t.Run(name, func(t *testing.T) {
				f := newClosedHelperFixture(t)
				deps := f.deps()
				set(f, &deps)
				_, exit := closedHelperEntry(context.Background(), closedHelperFiles{}, time.Now().Add(10*time.Second), deps)
				requireOneAttempt(t, f.events, len(f.frames), exit)
				if f.execCalls > 1 || f.readyCalls > 1 || f.acquired > 1 || f.callback > 1 {
					t.Fatalf("exec %d ready %d acquire %d callback %d", f.execCalls, f.readyCalls, f.acquired, f.callback)
				}
			})
		}
	})
	liveProbe := newLiveHelperFixture(t)
	if _, exit := liveProbe.entry(); exit != 0 {
		t.Fatal("control run", exit)
	}
	liveFinal := liveProbe.checks
	t.Run("live", func(t *testing.T) {
		for name, set := range map[string]func(*liveHelperFixture, *liveHelperDependencies){
			"success":      func(*liveHelperFixture, *liveHelperDependencies) {},
			"routes":       func(f *liveHelperFixture, _ *liveHelperDependencies) { f.routesPreErr = boom },
			"first-fence":  func(f *liveHelperFixture, _ *liveHelperDependencies) { f.failCheck, f.checkErr = 1, boom },
			"update-lock":  func(f *liveHelperFixture, _ *liveHelperDependencies) { f.acquireErr = boom },
			"marker":       func(f *liveHelperFixture, _ *liveHelperDependencies) { f.captureErr = boom },
			"ready-opaque": func(f *liveHelperFixture, _ *liveHelperDependencies) { f.readyErr = boom },
			"ready-clean":  func(f *liveHelperFixture, _ *liveHelperDependencies) { f.readyErr = clean },
			"ready-clean-frame-fails": func(f *liveHelperFixture, _ *liveHelperDependencies) {
				f.readyErr, f.emitErr = clean, boom
			},
			"identity-clean": func(f *liveHelperFixture, _ *liveHelperDependencies) {
				f.confirmErr = &processwait.Failure{Code: "process_reused"}
			},
			"identity-opaque": func(f *liveHelperFixture, _ *liveHelperDependencies) { f.confirmErr = boom },
			"emit":            func(f *liveHelperFixture, _ *liveHelperDependencies) { f.emitErr = boom },
			"wait": func(f *liveHelperFixture, _ *liveHelperDependencies) {
				f.waitErr = &processwait.Failure{Code: "process_running"}
			},
			"wait-panic":      func(f *liveHelperFixture, _ *liveHelperDependencies) { f.waitPanic = "wait" },
			"quit":            func(f *liveHelperFixture, _ *liveHelperDependencies) { f.quitErr = boom },
			"post-quit-fence": func(f *liveHelperFixture, _ *liveHelperDependencies) { f.failCheck, f.checkErr = 5, boom },
			"execute-clean": func(f *liveHelperFixture, _ *liveHelperDependencies) {
				f.execFn = func(context.Context, closedHelperExecution) (*executionapp.Result, error) { return nil, clean }
			},
			"execute-uncertain": func(f *liveHelperFixture, _ *liveHelperDependencies) {
				f.execFn = func(context.Context, closedHelperExecution) (*executionapp.Result, error) {
					return nil, &executionapp.Failure{Phase: "new_installed", Code: "move_uncertain", Uncertain: true}
				}
			},
			"execute-panic": func(f *liveHelperFixture, _ *liveHelperDependencies) {
				f.execFn = func(context.Context, closedHelperExecution) (*executionapp.Result, error) { panic("execute") }
			},
			"final-fence":  func(f *liveHelperFixture, _ *liveHelperDependencies) { f.failCheck, f.checkErr = liveFinal, boom },
			"cleanup":      func(f *liveHelperFixture, _ *liveHelperDependencies) { f.channelClose = boom },
			"routes-close": func(f *liveHelperFixture, _ *liveHelperDependencies) { f.routeClose = boom },
			"milestone": func(f *liveHelperFixture, d *liveHelperDependencies) {
				d.milestone = func(context.Context, releaseport.HelperRequest, ...releaseport.HelperRecoveryPolicies) (*executionapp.Milestone, error) {
					f.event("milestone")
					return nil, clean
				}
			},
		} {
			t.Run(name, func(t *testing.T) {
				f := newLiveHelperFixture(t)
				deps := f.deps()
				set(f, &deps)
				_, exit := liveHelperEntry(context.Background(), liveHelperFiles{}, time.Now().Add(10*time.Second), deps)
				requireOneAttempt(t, f.events, len(f.frames), exit)
				if f.execCalls > 1 || f.readyCalls > 1 || f.acquired > 1 {
					t.Fatalf("exec %d ready %d acquire %d", f.execCalls, f.readyCalls, f.acquired)
				}
			})
		}
	})
}

// Every outcome an execution reports reaches the terminal line unchanged: its
// own phase and code, the request's operation ID and the exit its kind selects
// (0 without a code, 70 with one or for a clean refusal). Both entries carry
// the one Execute result through custody and cleanup without remapping it.
func TestHelperEntryPassesEveryOutcomeCodeThrough(t *testing.T) {
	type outcome struct {
		result *executionapp.Result
		err    error
		phase  string
		code   string
		exit   int
	}
	var outcomes []outcome
	for _, phase := range []string{"verified", "rolled_back", "completed", "cancelled", "rollback_completed"} {
		outcomes = append(outcomes, outcome{result: &executionapp.Result{Phase: phase}, phase: phase, exit: 0})
	}
	for _, r := range []executionapp.Result{
		{Phase: "launch_requested", Code: "launch_failed"},
		{Phase: "rolled_back", Code: "target_verification"},
		{Phase: "rolled_back", Code: "target_uncertain"},
		{Phase: "verified", Code: "launch_unavailable"},
	} {
		outcomes = append(outcomes, outcome{result: &executionapp.Result{Phase: r.Phase, Code: r.Code}, phase: r.Phase, code: r.Code, exit: 70})
	}
	for _, phase := range []string{"refused", "prepared", "new_installed", "verified", "rolled_back", "launch_requested"} {
		for _, code := range []string{"app_missing", "canceled", "closed_rollback_journal_changed", "closed_rollback_pair", "closed_rollback_pair_changed", "digest", "effect", "exchange_identity", "exchange_unsupported", "failed_type", "failed_unexpected", "failure", "input", "journal_invalid", "journal_mismatch", "launch_failed", "launch_helper_identity", "launch_phase", "launch_unavailable", "lease_changed", "move_uncertain", "operation_exists", "predecessor_missing", "predecessor_state_unqualified", "readiness_required", "record_unknown", "recovery_pair", "recovery_policy_required", "rename_identity", "rollback_pair", "rollback_phase", "rollback_uncertain", "source_replaced", "staged_changed", "staged_missing", "staged_unexpected", "target_uncertain", "target_verification", "tree"} {
			outcomes = append(outcomes, outcome{err: &executionapp.Failure{Phase: phase, Code: code}, phase: phase, code: code, exit: 70})
		}
	}
	for _, f := range []helperrecovery.Failure{{Phase: "prepared", Code: "recovery_pair"}, {Phase: "prepared", Code: "predecessor_missing"}, {Phase: "refused", Code: "digest"}} {
		outcomes = append(outcomes, outcome{err: &helperrecovery.Failure{Phase: f.Phase, Code: f.Code}, phase: f.Phase, code: f.Code, exit: 70})
	}
	for _, o := range outcomes {
		want := `{"phase": "` + o.phase + `"`
		if o.code != "" {
			want += `, "error": "` + o.code + `"`
		}
		want += `, "operationId": "` + closedHelperEntryTestID + `"}` + "\n"
		execute := func(context.Context, closedHelperExecution) (*executionapp.Result, error) {
			if o.result != nil {
				copied := *o.result
				return &copied, o.err
			}
			return nil, o.err
		}
		t.Run(o.phase+"/"+o.code, func(t *testing.T) {
			f := newClosedHelperFixture(t)
			f.execFn = execute
			if line, exit := closedHelperEntryRun(t, f); exit != o.exit || string(line) != want || f.execCalls != 1 {
				t.Fatalf("closed: exit %d line %q exec %d, want %d %q", exit, line, f.execCalls, o.exit, want)
			}
			g := newLiveHelperFixture(t)
			g.execFn = execute
			if line, exit := g.entry(); exit != o.exit || string(line) != want || g.execCalls != 1 {
				t.Fatalf("live: exit %d line %q exec %d, want %d %q", exit, line, g.execCalls, o.exit, want)
			}
		})
	}
}
