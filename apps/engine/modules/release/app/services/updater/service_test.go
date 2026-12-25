package updater

import (
	"bytes"
	"context"
	"errors"
	"github.com/legrch/farol/apps/engine/modules/release/app/ports/capability"
	"github.com/legrch/farol/apps/engine/modules/release/app/ports/client"
	executionapp "github.com/legrch/farol/apps/engine/modules/release/app/services/execution"
	inputapp "github.com/legrch/farol/apps/engine/modules/release/app/services/input"
	protocolapp "github.com/legrch/farol/apps/engine/modules/release/app/services/protocol"
	"github.com/legrch/farol/apps/engine/modules/release/app/services/recovery"
	"github.com/legrch/farol/apps/engine/modules/release/app/services/wait"
	release "github.com/legrch/farol/apps/engine/modules/release/domain"
	updaterdomain "github.com/legrch/farol/apps/engine/modules/release/domain/updater"
	inputnative "github.com/legrch/farol/apps/engine/modules/release/infra/native/input"
	protocolnative "github.com/legrch/farol/apps/engine/modules/release/infra/native/protocol"
	updaternative "github.com/legrch/farol/apps/engine/modules/release/infra/native/updater"
	"reflect"
	"testing"
	"time"
)

// The updater's own tests drive the private compositions through PRIVATE
// SYMBOLIC seams. The real parser, codecs, Milestone, clock and gates take
// part; no descriptor of the test process and no native custody is touched.
// The native lanes in tests/native/updater exercise the compiled entries.

// testProtocols is the production protocol owner over the real parser and
// codec.
func testProtocols() capability.UpdaterProtocols {
	return protocolapp.Binder{Parser: inputapp.NewRequests(inputnative.JSONDecoder{}), Codec: protocolnative.JSONCodec{}}
}

// testShared is the production protocol, Milestone, clock and gate owners.
func testShared() shared {
	return shared{bind: testProtocols().Bind, milestone: executionapp.Milestones{}.New, clock: updaternative.Clock{}, gates: updaternative.Gates{}}
}

// testState is an active scope state with its own fresh gates and clock.
func testState(s state) *state { return testShared().state(s) }

// testService is the Service over the production pure owners and the given
// installation effects.
func testService(installation client.UpdaterInstallation) *Service {
	return New(Dependencies{
		Installation: installation, Clock: updaternative.Clock{}, Gates: updaternative.Gates{},
		Protocols: testProtocols(), Milestones: executionapp.Milestones{}, Recovery: recovery.Policies{}, Waits: wait.Waits{},
	})
}

// productionService is the Service exactly as boot composes it.
func productionService() *Service {
	return New(Dependencies{
		Custody: updaternative.Custody{Waits: wait.Waits{}}, Installation: updaternative.Installation{},
		Clock: updaternative.Clock{}, Gates: updaternative.Gates{}, Protocols: testProtocols(),
		Milestones: executionapp.Milestones{}, Recovery: recovery.Policies{}, Waits: wait.Waits{},
	})
}

// recordFiles is a symbolic borrowed route set that records each log line as
// "phase:code" in write order.
type recordFiles struct {
	records []string
	binding release.JournalDirectory
	bound   bool
}

func (r *recordFiles) Binding() (release.JournalDirectory, bool) { return r.binding, r.bound }
func (r *recordFiles) Log(phase, code string)                    { r.records = append(r.records, phase+":"+code) }

// requireRecords asserts the exact log records in write order.
func requireRecords(t *testing.T, files *recordFiles, want ...string) {
	t.Helper()
	if !reflect.DeepEqual(files.records, want) && !(len(files.records) == 0 && len(want) == 0) {
		t.Fatalf("log records\n got %q\nwant %q", files.records, want)
	}
}

// fixtureLease is a symbolic inherited lease.
type fixtureLease struct{}

func (fixtureLease) Borrow(fn func() error) error { return fn() }

// lineOf renders an outcome exactly as the command does (see
// apps/engine/modules/release/command/updater, which pins the bytes): the terminal line and
// its exit code.
func lineOf(o updaterdomain.Outcome) ([]byte, int) {
	line := `{"phase": "` + o.Phase + `"`
	if o.Code != "" {
		line += `, "error": "` + o.Code + `"`
	}
	if o.OperationID != "" {
		line += `, "operationId": "` + o.OperationID + `"`
	}
	line += "}\n"
	switch o.Kind {
	case updaterdomain.Succeeded:
		return []byte(line), 0
	case updaterdomain.Refused:
		return []byte(line), 70
	}
	return []byte(line), 79
}

func closedEntryLine(ctx context.Context, until time.Time, deps closedDependencies) ([]byte, int) {
	return lineOf(closedEntry(ctx, until, deps))
}

func liveEntryLine(ctx context.Context, until time.Time, deps liveDependencies) ([]byte, int) {
	return lineOf(liveEntry(ctx, until, deps))
}

func terminalLine(operationID string, result *capability.UpdaterResult, err error) ([]byte, int) {
	return lineOf(terminal(operationID, result, err))
}

func TestClosedHelperProductionDependenciesSelectExecution(t *testing.T) {
	d := productionService().closed()
	if d.execute == nil || d.ready == nil {
		t.Fatal("production composition lost its execution or readiness seam")
	}
}

// Production composition supplies the boot-adapted recovery owner and the real
// Milestone constructor.
func TestLiveHelperProductionDependenciesCarryTheRecoveryOwner(t *testing.T) {
	deps := productionService().live()
	if _, ok := deps.recovery.(recovery.Policies); !ok || deps.milestone == nil {
		t.Fatal("production composition lost the recovery owner", deps.recovery, deps.milestone == nil)
	}
	for _, action := range []string{"recover", "apply", "rollback"} {
		request := release.HelperRequest{Action: action, Relaunch: true}
		if m, err := liveMilestone(context.Background(), request, deps); err != nil || m == nil {
			t.Fatalf("%s: milestone %v err %v", action, m, err)
		}
	}
	// A recover without a composed owner builds a Milestone that refuses at
	// readiness (recovery_policy_required); it never invents a substitute. The
	// Milestone constructor itself is always the Service's own port.
	deps.recovery = nil
	if m, err := liveMilestone(context.Background(), release.HelperRequest{Action: "recover", Relaunch: true}, deps); err != nil || m == nil {
		t.Fatalf("milestone %v err %v", m, err)
	}
}

func TestLiveHelperProductionDependenciesMeasureThisProcess(t *testing.T) {
	if productionService().live().measure == nil {
		t.Fatal("production composition lost its self measurement")
	}
}

// These witnesses use the same private symbolic seams as the closed helper unit
// tests. They never wrap descriptors 3-6 of the test process and never reach a
// native owner; the native lane exercises the real compiled entry.

const closedHelperEntryTestID = "11111111111111111111111111111111"

func closedHelperEntryRun(t *testing.T, f *closedHelperFixture) ([]byte, int) {
	t.Helper()
	return closedEntryLine(context.Background(), time.Now().Add(10*time.Second), f.deps())
}

func TestClosedHelperEntrySuccessWritesVerifiedLine(t *testing.T) {
	for _, action := range []string{"apply", "rollback"} {
		t.Run(action, func(t *testing.T) {
			f := newClosedHelperFixture(t)
			phase := map[string]string{"apply": "verified", "rollback": "rolled_back"}[action]
			f.execFn = func(context.Context, execution) (*capability.UpdaterResult, error) {
				return &capability.UpdaterResult{Phase: phase}, nil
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
	f.execFn = func(context.Context, execution) (*capability.UpdaterResult, error) {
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
	f.execFn = func(context.Context, execution) (*capability.UpdaterResult, error) {
		return &capability.UpdaterResult{Phase: "rolled_back", Code: "target_unverified"}, nil
	}
	line, exit := closedHelperEntryRun(t, f)
	want := `{"phase": "rolled_back", "error": "target_unverified", "operationId": "` + closedHelperEntryTestID + `"}` + "\n"
	if exit != 70 || string(line) != want {
		t.Fatalf("exit %d line %q", exit, line)
	}
}

func TestClosedHelperEntryUnknownFailuresAreSeventyNine(t *testing.T) {
	unknown := `{"phase": "unknown", "error": "internal", "operationId": "` + closedHelperEntryTestID + `"}` + "\n"
	for name, fn := range map[string]func(context.Context, execution) (*capability.UpdaterResult, error){
		"uncertain": func(context.Context, execution) (*capability.UpdaterResult, error) {
			return nil, &executionapp.Failure{Phase: "new_installed", Code: "x", Uncertain: true}
		},
		"internal": func(context.Context, execution) (*capability.UpdaterResult, error) {
			return nil, &executionapp.Failure{Phase: "new_installed", Code: "x", Internal: true}
		},
		"foreign": func(context.Context, execution) (*capability.UpdaterResult, error) {
			return nil, errors.New("foreign")
		},
		"wrapped": func(context.Context, execution) (*capability.UpdaterResult, error) {
			return nil, errors.Join(&executionapp.Failure{Phase: "prepared", Code: "staged_changed"})
		},
		"panic": func(context.Context, execution) (*capability.UpdaterResult, error) {
			panic("executor")
		},
		"nil-result": func(context.Context, execution) (*capability.UpdaterResult, error) {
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
// executes or takes the update lock; the full matrix is refusal_test.go.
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
	deps.take = func() (client.UpdaterInput, client.UpdaterChannels, client.UpdaterLease, error) { panic("take") }
	line, exit := closedEntryLine(context.Background(), time.Now().Add(time.Second), deps)
	if exit != 79 || string(line) != "{\"phase\": \"unknown\", \"error\": \"internal\"}\n" {
		t.Fatalf("exit %d line %q", exit, line)
	}
}

func TestClosedHelperEntryMissingReadyIsUnknown(t *testing.T) {
	f := newClosedHelperFixture(t)
	deps := f.deps()
	deps.ready = nil
	_, exit := closedEntryLine(context.Background(), time.Now().Add(time.Second), deps)
	if exit != 79 || len(f.frames) != 0 {
		t.Fatal("nil readiness seam reached the ACK", exit)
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
		for name, set := range map[string]func(*closedHelperFixture, *closedDependencies){
			"success": func(*closedHelperFixture, *closedDependencies) {},
			"take": func(f *closedHelperFixture, d *closedDependencies) {
				take := d.take
				d.take = func() (client.UpdaterInput, client.UpdaterChannels, client.UpdaterLease, error) {
					i, c, l, _ := take()
					return i, c, l, boom
				}
			},
			"read":         func(f *closedHelperFixture, _ *closedDependencies) { f.inputErr = boom },
			"routes":       func(f *closedHelperFixture, _ *closedDependencies) { f.routesPreErr = boom },
			"first-fence":  func(f *closedHelperFixture, _ *closedDependencies) { f.failCheck, f.checkErr = 1, boom },
			"ready-opaque": func(f *closedHelperFixture, _ *closedDependencies) { f.readyErr = boom },
			"ready-clean":  func(f *closedHelperFixture, _ *closedDependencies) { f.readyErr = clean },
			"ready-clean-frame-fails": func(f *closedHelperFixture, _ *closedDependencies) {
				f.readyErr, f.emitErr = clean, boom
			},
			"emit":           func(f *closedHelperFixture, _ *closedDependencies) { f.emitErr = boom },
			"continuation":   func(f *closedHelperFixture, _ *closedDependencies) { f.continueErr = boom },
			"mismatch":       func(f *closedHelperFixture, _ *closedDependencies) { f.continuation = []byte("{}") },
			"update-lock":    func(f *closedHelperFixture, _ *closedDependencies) { f.acquireErr = boom },
			"post-ack-fence": func(f *closedHelperFixture, _ *closedDependencies) { f.failCheck, f.checkErr = 3, boom },
			"execute-clean": func(f *closedHelperFixture, _ *closedDependencies) {
				f.execFn = func(context.Context, execution) (*capability.UpdaterResult, error) { return nil, clean }
			},
			"execute-uncertain": func(f *closedHelperFixture, _ *closedDependencies) {
				f.execFn = func(context.Context, execution) (*capability.UpdaterResult, error) {
					return nil, &executionapp.Failure{Phase: "new_installed", Code: "move_uncertain", Uncertain: true}
				}
			},
			"execute-opaque": func(f *closedHelperFixture, _ *closedDependencies) {
				f.execFn = func(context.Context, execution) (*capability.UpdaterResult, error) { return nil, boom }
			},
			"execute-panic": func(f *closedHelperFixture, _ *closedDependencies) {
				f.execFn = func(context.Context, execution) (*capability.UpdaterResult, error) { panic("execute") }
			},
			"execute-nil": func(f *closedHelperFixture, _ *closedDependencies) {
				f.execFn = func(context.Context, execution) (*capability.UpdaterResult, error) { return nil, nil }
			},
			"final-fence": func(f *closedHelperFixture, _ *closedDependencies) { f.failCheck, f.checkErr = closedFinal, boom },
			"cleanup": func(f *closedHelperFixture, _ *closedDependencies) {
				f.channelClose, f.admissionClose = boom, boom
			},
			"routes-close": func(f *closedHelperFixture, _ *closedDependencies) { f.routeClose = boom },
			"open-opaque": func(f *closedHelperFixture, d *closedDependencies) {
				d.open = func(context.Context, release.HelperRequest, time.Time) (client.UpdaterRoutes, error) {
					f.event("open")
					return nil, boom
				}
			},
		} {
			t.Run(name, func(t *testing.T) {
				f := newClosedHelperFixture(t)
				deps := f.deps()
				set(f, &deps)
				_, exit := closedEntryLine(context.Background(), time.Now().Add(10*time.Second), deps)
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
		for name, set := range map[string]func(*liveHelperFixture, *liveDependencies){
			"success":      func(*liveHelperFixture, *liveDependencies) {},
			"routes":       func(f *liveHelperFixture, _ *liveDependencies) { f.routesPreErr = boom },
			"first-fence":  func(f *liveHelperFixture, _ *liveDependencies) { f.failCheck, f.checkErr = 1, boom },
			"update-lock":  func(f *liveHelperFixture, _ *liveDependencies) { f.acquireErr = boom },
			"marker":       func(f *liveHelperFixture, _ *liveDependencies) { f.captureErr = boom },
			"ready-opaque": func(f *liveHelperFixture, _ *liveDependencies) { f.readyErr = boom },
			"ready-clean":  func(f *liveHelperFixture, _ *liveDependencies) { f.readyErr = clean },
			"ready-clean-frame-fails": func(f *liveHelperFixture, _ *liveDependencies) {
				f.readyErr, f.emitErr = clean, boom
			},
			"identity-clean": func(f *liveHelperFixture, _ *liveDependencies) {
				f.confirmErr = &wait.Failure{Code: "process_reused"}
			},
			"identity-opaque": func(f *liveHelperFixture, _ *liveDependencies) { f.confirmErr = boom },
			"emit":            func(f *liveHelperFixture, _ *liveDependencies) { f.emitErr = boom },
			"wait": func(f *liveHelperFixture, _ *liveDependencies) {
				f.waitErr = &wait.Failure{Code: "process_running"}
			},
			"wait-panic":      func(f *liveHelperFixture, _ *liveDependencies) { f.waitPanic = "wait" },
			"quit":            func(f *liveHelperFixture, _ *liveDependencies) { f.quitErr = boom },
			"post-quit-fence": func(f *liveHelperFixture, _ *liveDependencies) { f.failCheck, f.checkErr = 5, boom },
			"execute-clean": func(f *liveHelperFixture, _ *liveDependencies) {
				f.execFn = func(context.Context, execution) (*capability.UpdaterResult, error) { return nil, clean }
			},
			"execute-uncertain": func(f *liveHelperFixture, _ *liveDependencies) {
				f.execFn = func(context.Context, execution) (*capability.UpdaterResult, error) {
					return nil, &executionapp.Failure{Phase: "new_installed", Code: "move_uncertain", Uncertain: true}
				}
			},
			"execute-panic": func(f *liveHelperFixture, _ *liveDependencies) {
				f.execFn = func(context.Context, execution) (*capability.UpdaterResult, error) { panic("execute") }
			},
			"final-fence":  func(f *liveHelperFixture, _ *liveDependencies) { f.failCheck, f.checkErr = liveFinal, boom },
			"cleanup":      func(f *liveHelperFixture, _ *liveDependencies) { f.channelClose = boom },
			"routes-close": func(f *liveHelperFixture, _ *liveDependencies) { f.routeClose = boom },
			"milestone": func(f *liveHelperFixture, d *liveDependencies) {
				d.milestone = func(context.Context, release.HelperRequest, ...capability.HelperRecoveryPolicies) (capability.UpdaterMilestone, error) {
					f.event("milestone")
					return nil, clean
				}
			},
		} {
			t.Run(name, func(t *testing.T) {
				f := newLiveHelperFixture(t)
				deps := f.deps()
				set(f, &deps)
				_, exit := liveEntryLine(context.Background(), time.Now().Add(10*time.Second), deps)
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
		result *capability.UpdaterResult
		err    error
		phase  string
		code   string
		exit   int
	}
	var outcomes []outcome
	for _, phase := range []string{"verified", "rolled_back", "completed", "cancelled", "rollback_completed"} {
		outcomes = append(outcomes, outcome{result: &capability.UpdaterResult{Phase: phase}, phase: phase, exit: 0})
	}
	for _, r := range []capability.UpdaterResult{
		{Phase: "launch_requested", Code: "launch_failed"},
		{Phase: "rolled_back", Code: "target_verification"},
		{Phase: "rolled_back", Code: "target_uncertain"},
		{Phase: "verified", Code: "launch_unavailable"},
	} {
		outcomes = append(outcomes, outcome{result: &capability.UpdaterResult{Phase: r.Phase, Code: r.Code}, phase: r.Phase, code: r.Code, exit: 70})
	}
	for _, phase := range []string{"refused", "prepared", "new_installed", "verified", "rolled_back", "launch_requested"} {
		for _, code := range []string{"app_missing", "canceled", "closed_rollback_journal_changed", "closed_rollback_pair", "closed_rollback_pair_changed", "digest", "effect", "exchange_identity", "exchange_unsupported", "failed_type", "failed_unexpected", "failure", "input", "journal_invalid", "journal_mismatch", "launch_failed", "launch_helper_identity", "launch_phase", "launch_unavailable", "lease_changed", "move_uncertain", "operation_exists", "predecessor_missing", "predecessor_state_unqualified", "readiness_required", "record_unknown", "recovery_pair", "recovery_policy_required", "rename_identity", "rollback_pair", "rollback_phase", "rollback_uncertain", "source_replaced", "staged_changed", "staged_missing", "staged_unexpected", "target_uncertain", "target_verification", "tree"} {
			outcomes = append(outcomes, outcome{err: &executionapp.Failure{Phase: phase, Code: code}, phase: phase, code: code, exit: 70})
		}
	}
	for _, f := range []recovery.Failure{{Phase: "prepared", Code: "recovery_pair"}, {Phase: "prepared", Code: "predecessor_missing"}, {Phase: "refused", Code: "digest"}} {
		outcomes = append(outcomes, outcome{err: &recovery.Failure{Phase: f.Phase, Code: f.Code}, phase: f.Phase, code: f.Code, exit: 70})
	}
	for _, o := range outcomes {
		want := `{"phase": "` + o.phase + `"`
		if o.code != "" {
			want += `, "error": "` + o.code + `"`
		}
		want += `, "operationId": "` + closedHelperEntryTestID + `"}` + "\n"
		execute := func(context.Context, execution) (*capability.UpdaterResult, error) {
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

// refusingCustody takes nothing: every run ends before any request work.
type refusingCustody struct {
	client.UpdaterCustody
	err   error
	pid   int
	probe client.UpdaterProbe
}

func (c refusingCustody) TakeClosed() (client.UpdaterInput, client.UpdaterChannels, client.UpdaterLease, error) {
	return nil, nil, nil, c.err
}
func (c refusingCustody) TakeLive() (client.UpdaterInput, client.UpdaterAck, error) {
	return nil, nil, c.err
}
func (c refusingCustody) Self() (int, client.UpdaterProbe, error) { return c.pid, c.probe, c.err }

// measureWaits records the measurement it was asked for.
type measureWaits struct {
	capability.UpdaterWaits
	pid   *int
	probe *client.UpdaterProbe
}

func (w measureWaits) Measure(_ context.Context, _ time.Time, pid int, probe client.UpdaterProbe, _ client.ProcessWaitClock) (release.HelperSelfIdentity, error) {
	*w.pid, *w.probe = pid, probe
	return release.HelperSelfIdentity{PID: int64(pid), ProcessStart: "birth"}, nil
}

// Each public operation makes its one attempt and folds every failure into the
// outcome; the error is always nil.
func TestServiceFoldsEveryFailureIntoTheOutcome(t *testing.T) {
	s := New(Dependencies{Custody: refusingCustody{err: errors.New("private")}, Clock: updaternative.Clock{}, Gates: updaternative.Gates{}, Protocols: testProtocols(), Milestones: executionapp.Milestones{}})
	until := time.Now().Add(time.Second)
	closed, err := s.Closed(context.Background(), ClosedCommand{Until: until})
	if err != nil || closed == nil || closed.Outcome != updaterdomain.Lost("") {
		t.Fatal(closed, err)
	}
	live, err := s.Live(context.Background(), LiveCommand{Until: until})
	if err != nil || live == nil || live.Outcome != updaterdomain.Lost("") {
		t.Fatal(live, err)
	}
}

// The self measurement observes this process through the custody's own probe
// and the process-wait owner, and refuses when custody cannot name it.
func TestServiceMeasuresThroughCustodyAndWaits(t *testing.T) {
	var pid int
	var probe client.UpdaterProbe
	own := struct{ client.UpdaterProbe }{}
	s := New(Dependencies{Custody: refusingCustody{pid: 4321, probe: own}, Clock: updaternative.Clock{}, Waits: measureWaits{pid: &pid, probe: &probe}})
	self, err := s.measure(context.Background(), time.Now().Add(time.Second))
	if err != nil || self != (release.HelperSelfIdentity{PID: 4321, ProcessStart: "birth"}) || pid != 4321 || probe != client.UpdaterProbe(own) {
		t.Fatal(self, err, pid, probe)
	}
	cause := errors.New("private")
	pid = 0
	s = New(Dependencies{Custody: refusingCustody{err: cause}, Clock: updaternative.Clock{}, Waits: measureWaits{pid: &pid, probe: &probe}})
	if self, err = s.measure(context.Background(), time.Now().Add(time.Second)); err != cause || self != (release.HelperSelfIdentity{}) || pid != 0 {
		t.Fatal("an unnamed process was measured", self, err)
	}
}
