package updater

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"github.com/legrch/farol/apps/engine/modules/release/app/ports/capability"
	"github.com/legrch/farol/apps/engine/modules/release/app/ports/client"
	"github.com/legrch/farol/apps/engine/modules/release/app/ports/repo"
	"github.com/legrch/farol/apps/engine/modules/release/app/ports/store"
	executionapp "github.com/legrch/farol/apps/engine/modules/release/app/services/execution"
	release "github.com/legrch/farol/apps/engine/modules/release/domain"
	updaternative "github.com/legrch/farol/apps/engine/modules/release/infra/native/updater"
	"reflect"
	"strings"
	"testing"
	"time"
)

func TestClosedHelperJournalAdmissionRefusals(t *testing.T) {
	ctx := context.Background()
	op := release.Operation{ID: closedHelperExecID}
	binding := release.JournalDirectory{Device: "1", Inode: "2", ParentDevice: "3", ParentInode: "4"}
	build := func(f *closedHelperFixture, held bool) (*journalAdmission, *state) {
		state := testState(state{request: closedHelperRequestFixtureParsed(t), original: ctx, until: f.until, admission: closedHelperFixtureAdmission{f}, updateHeld: held})
		return &journalAdmission{helper: helper{state}, gate: &fakeGate{}, operation: op, binding: binding}, state
	}
	t.Run("nil-and-zero", func(t *testing.T) {
		for _, a := range []*journalAdmission{nil, {}, {operation: op, binding: binding}} {
			if a.JournalGate() != nil || !a.JournalUnknown(op) || !errors.Is(a.ReverifyJournal(ctx, op, binding), release.JournalUnproven) {
				t.Fatal("unbound writer admission accepted")
			}
			a.RetainJournalUnknown(op) // Must not panic.
		}
	})
	t.Run("before-acquire-update", func(t *testing.T) {
		f := newClosedHelperFixture(t)
		a, state := build(f, false)
		if a.JournalGate() != nil || !a.JournalUnknown(op) || !errors.Is(a.ReverifyJournal(ctx, op, binding), release.JournalUnproven) {
			t.Fatal("a scope without the acquired update lock was admitted")
		}
		if f.checks != 0 || state.unknown() != nil {
			t.Fatal("refusal performed custody work or retained uncertainty")
		}
	})
	t.Run("held-then-ended", func(t *testing.T) {
		f := newClosedHelperFixture(t)
		a, state := build(f, true)
		if a.JournalGate() == nil || a.JournalUnknown(op) {
			t.Fatal("held scope refused")
		}
		if err := a.ReverifyJournal(ctx, op, binding); err != nil || f.checks != 1 {
			t.Fatal("held scope did not run its custody check", err, f.checks)
		}
		state.end()
		if a.ReverifyJournal(ctx, op, binding) == nil || f.checks != 1 {
			t.Fatal("ended scope renewed custody authority")
		}
	})
	t.Run("mismatch", func(t *testing.T) {
		f := newClosedHelperFixture(t)
		a, _ := build(f, true)
		other := op
		other.ID = strings.Repeat("9", 32)
		moved := binding
		moved.Inode = "5"
		if !errors.Is(a.ReverifyJournal(ctx, other, binding), release.JournalUnproven) || !errors.Is(a.ReverifyJournal(ctx, op, moved), release.JournalUnproven) || !errors.Is(a.ReverifyJournal(nil, op, binding), release.JournalUnproven) || !a.JournalUnknown(other) || f.checks != 0 {
			t.Fatal("mismatched operation, binding or context accepted")
		}
	})
	t.Run("retained-unknown", func(t *testing.T) {
		f := newClosedHelperFixture(t)
		a, state := build(f, true)
		a.RetainJournalUnknown(op)
		if !a.JournalUnknown(op) || state.unknown() == nil {
			t.Fatal("journal uncertainty not retained")
		}
		if a.ReverifyJournal(ctx, op, binding) == nil || f.checks != 0 {
			t.Fatal("unknown scope performed native work")
		}
	})
}

// The callback scope alone carries the update-held fact; the preflight scope
// never does, even though it shares the same native admission.
func TestClosedHelperUpdateHeldOnlyInCallbackScope(t *testing.T) {
	f := newClosedHelperFixture(t)
	var held bool
	var callbackState *state
	if err := f.run(context.Background(), func(h helper) error {
		held, callbackState = h.state.updateHeld, h.state
		if !closedHelperHas(f.events, "acquire") {
			t.Fatal("callback began before AcquireUpdate")
		}
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	if !held || callbackState == f.readyHelper.state {
		t.Fatal("callback scope did not carry the acquired update lock")
	}
	if f.readyHelper.state.updateHeld {
		t.Fatal("preflight scope claimed an update lock")
	}
	// A preflight helper cannot execute even if it somehow had inputs.
	f2 := newClosedHelperFixture(t)
	f2.readyResult = &executionapp.Readiness{}
	if err := f2.run(context.Background(), nil); err != nil {
		t.Fatal(err)
	}
	if _, err := f2.readyHelper.execute(context.Background()); err == nil || f2.execCalls != 0 {
		t.Fatal("preflight helper executed")
	}
}

func TestClosedHelperExecuteIsSingleConsume(t *testing.T) {
	f := newClosedHelperFixture(t)
	var first, second *capability.UpdaterResult
	var firstErr, secondErr, withFilesErr error
	err := f.run(context.Background(), func(h helper) error {
		first, firstErr = h.execute(context.Background())
		second, secondErr = h.execute(context.Background())
		withFilesErr = h.withFiles(context.Background(), nil)
		return nil
	})
	if firstErr != nil || first == nil || *first != (capability.UpdaterResult{Phase: "verified"}) {
		t.Fatal("first execute did not return the result", first, firstErr)
	}
	if second != nil || secondErr == nil || withFilesErr == nil {
		t.Fatal("a consumed scope accepted another borrow", second, secondErr, withFilesErr)
	}
	if f.execCalls != 1 {
		t.Fatalf("Execute ran %d times", f.execCalls)
	}
	// The second refusal was not an effect: the scope is still clean.
	if err != nil {
		t.Fatal(err)
	}
}

func TestClosedHelperExecuteFencesAroundExecuteAndPassesCopy(t *testing.T) {
	f := newClosedHelperFixture(t)
	var seen execution
	checksDuring := 0
	f.execFn = func(_ context.Context, in execution) (*capability.UpdaterResult, error) {
		seen, checksDuring = in, f.checks
		in.request.PID = 9 // A mutation of the copy must not reach the scope.
		return &capability.UpdaterResult{Phase: "rolled_back", Code: "target_verification"}, nil
	}
	var result *capability.UpdaterResult
	var before int
	if err := f.run(context.Background(), func(h helper) error {
		before = f.checks
		var e error
		result, e = h.execute(context.Background())
		if e != nil {
			t.Fatal(e)
		}
		if h.state.request.PID == 9 {
			t.Fatal("executor mutated the scope's request")
		}
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	if result == nil || *result != (capability.UpdaterResult{Phase: "rolled_back", Code: "target_verification"}) {
		t.Fatal("result changed", result)
	}
	if checksDuring != before+1 || f.checks < before+2 {
		t.Fatalf("custody not rechecked before and after Execute: before=%d during=%d after=%d", before, checksDuring, f.checks)
	}
	if seen.milestone == nil || seen.readiness == nil || seen.files != f.routesFiles || !seen.until.Equal(f.until) {
		t.Fatal("executor did not receive the scope's retained inputs")
	}
}

func TestClosedHelperExecuteFailureClassification(t *testing.T) {
	clean := &executionapp.Failure{Code: "readiness_required", Phase: "refused"}
	// Exactly the application's output for a clean native refusal: operation.call
	// always joins the native cause, with Internal and Uncertain both false.
	digest := &executionapp.Failure{Code: "digest", Phase: "refused", Cause: errors.Join(&release.HelperRecoveryFailure{Code: "digest", Phase: "refused"}, nil)}
	cases := []struct {
		name      string
		fn        func(*closedHelperFixture, context.Context, execution) (*capability.UpdaterResult, error)
		wantErr   error // returned unchanged when non-nil
		retained  bool
		wantNilOK bool
	}{
		{name: "clean-refusal-is-direct-and-retains-nothing", fn: func(*closedHelperFixture, context.Context, execution) (*capability.UpdaterResult, error) {
			return nil, clean
		}, wantErr: clean},
		{name: "uncertain-failure", retained: true, fn: func(*closedHelperFixture, context.Context, execution) (*capability.UpdaterResult, error) {
			return nil, &executionapp.Failure{Code: "x", Phase: "refused", Uncertain: true}
		}},
		{name: "internal-failure", retained: true, fn: func(*closedHelperFixture, context.Context, execution) (*capability.UpdaterResult, error) {
			return nil, &executionapp.Failure{Code: "x", Phase: "refused", Internal: true}
		}},
		{name: "digest-refusal-shaped-like-the-application", fn: func(*closedHelperFixture, context.Context, execution) (*capability.UpdaterResult, error) {
			return nil, digest
		}, wantErr: digest},
		{name: "opaque-error", retained: true, fn: func(*closedHelperFixture, context.Context, execution) (*capability.UpdaterResult, error) {
			return nil, errors.New("opaque")
		}},
		{name: "wrapped-clean-failure", retained: true, fn: func(*closedHelperFixture, context.Context, execution) (*capability.UpdaterResult, error) {
			return nil, fmt.Errorf("wrapped: %w", clean)
		}},
		{name: "nil-nil", retained: true, fn: func(*closedHelperFixture, context.Context, execution) (*capability.UpdaterResult, error) {
			return nil, nil
		}},
		{name: "panic", retained: true, fn: func(*closedHelperFixture, context.Context, execution) (*capability.UpdaterResult, error) {
			panic("boom")
		}},
		{name: "error-beside-result", retained: true, fn: func(*closedHelperFixture, context.Context, execution) (*capability.UpdaterResult, error) {
			return &capability.UpdaterResult{Phase: "verified"}, errors.New("late")
		}},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			f := newClosedHelperFixture(t)
			f.execFn = func(ctx context.Context, in execution) (*capability.UpdaterResult, error) {
				return c.fn(f, ctx, in)
			}
			var result *capability.UpdaterResult
			var execErr error
			var state *state
			outer := f.run(context.Background(), func(h helper) error {
				state = h.state
				result, execErr = h.execute(context.Background())
				return nil
			})
			if result != nil || execErr == nil {
				t.Fatal("failed execution reported a result", result, execErr)
			}
			if c.wantErr != nil {
				if execErr != c.wantErr || state.unknown() != nil || outer != nil {
					t.Fatal("clean refusal was wrapped or retained", execErr, outer)
				}
			} else {
				if execErr.Error() != "release_closed_helper_refused_or_unknown" || state.unknown() == nil || outer == nil {
					t.Fatal("unclean failure was not retained as unknown", execErr, outer)
				}
			}
			if f.execCalls != 1 {
				t.Fatal("Execute count", f.execCalls)
			}
			// The terminal line never reads a failed execution as success.
			line, exit := terminalLine(closedHelperExecID, result, execErr)
			if exit == 0 || bytes.Contains(line, []byte(`"verified"`)) {
				t.Fatal("failure mapped to success", string(line))
			}
			if c.wantErr == nil && exit != 79 {
				t.Fatalf("unclean failure exited %d", exit)
			}
		})
	}
}

// A custody failure after Execute committed an effect is never success: the
// post-Execute fence inside execute, and the scope's final check after the
// callback returned, both end as unknown (79).
func TestClosedHelperFinalCheckFailureAfterExecuteIsUnknown(t *testing.T) {
	cause := errors.New("custody lost after effect")
	t.Run("post-execute-fence", func(t *testing.T) {
		f := newClosedHelperFixture(t)
		f.checkErr = cause
		f.execFn = func(context.Context, execution) (*capability.UpdaterResult, error) {
			f.failCheck = f.checks + 1 // The fence that follows Execute.
			return &capability.UpdaterResult{Phase: "verified"}, nil
		}
		var result *capability.UpdaterResult
		var execErr error
		outer := f.run(context.Background(), func(h helper) error {
			result, execErr = h.execute(context.Background())
			return nil
		})
		if result != nil || execErr == nil || outer == nil {
			t.Fatal("custody loss after Execute read as success", result, execErr, outer)
		}
		if !errors.Is(execErr, cause) {
			t.Fatal("original custody cause lost")
		}
		if line, exit := terminalLine(closedHelperExecID, result, execErr); exit != 79 || !strings.Contains(string(line), `"unknown"`) {
			t.Fatal("not unknown", exit, string(line))
		}
	})
	t.Run("scope-final-check", func(t *testing.T) {
		f := newClosedHelperFixture(t)
		f.checkErr = cause
		var result *capability.UpdaterResult
		var execErr error
		outer := f.run(context.Background(), func(h helper) error {
			result, execErr = h.execute(context.Background())
			f.failCheck = f.checks + 1 // The scope's check after the callback.
			return nil
		})
		if execErr != nil || result == nil || *result != (capability.UpdaterResult{Phase: "verified"}) {
			t.Fatal("setup: Execute should have succeeded", result, execErr)
		}
		if outer == nil || !errors.Is(outer, cause) {
			t.Fatal("final check failure did not surface", outer)
		}
		// A caller that captured a clean result still gets the scope error: the
		// non-nil error governs the terminal classification.
		if line, exit := terminalLine(closedHelperExecID, result, outer); exit != 79 {
			t.Fatal("captured success outlived a failed final check", exit, string(line))
		}
	})
}

// quitNoteAdmission is a symbolic live admission that carries a Quit note (the
// native live admission's QuitNote; the closed one has none).
type quitNoteAdmission struct {
	closedHelperFixtureAdmission
	note string
}

func (a quitNoteAdmission) QuitNote() string { return a.note }

// The runtime receives the live admission's Quit note and nothing from the
// closed one, and every custody capability of the scope.
func TestClosedHelperNativeConfigCarriesTheLiveQuitNoteOnly(t *testing.T) {
	request := release.HelperRequest{OperationID: closedHelperExecID}
	until := time.Now().Add(time.Minute)
	for _, tc := range []struct {
		name      string
		admission client.UpdaterAdmission
		note      string
	}{
		{"live", quitNoteAdmission{note: "predecessor_drain_unconfirmed"}, "predecessor_drain_unconfirmed"},
		{"live-without-note", quitNoteAdmission{}, ""},
		{"closed", closedHelperFixtureAdmission{}, ""},
		{"none", nil, ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			helper := helper{&state{admission: tc.admission}}
			config := nativeConfig(execution{request: request, until: until, helper: helper}, nil, nil)
			if config.QuitNote != tc.note {
				t.Fatalf("quit note %q, want %q", config.QuitNote, tc.note)
			}
			if config.Request.OperationID != closedHelperExecID || !config.Until.Equal(until) || config.Reverify == nil || config.Unknown == nil || config.RetainUnknown == nil || config.PhaseLog == nil {
				t.Fatal("runtime configuration lost a scope capability")
			}
		})
	}
	if config := nativeConfig(execution{}, nil, nil); config.QuitNote != "" {
		t.Fatal("a scopeless execution carried a quit note")
	}
}

// The runtime configuration carries the launch capabilities exactly when the
// execution does: a live relaunch execution wires both, anything else neither.
func TestClosedHelperNativeConfigWiresRelaunchCapabilitiesOnlyWhenCarried(t *testing.T) {
	measure := func(context.Context, time.Time) (release.HelperSelfIdentity, error) {
		return release.HelperSelfIdentity{}, nil
	}
	arguments := func(context.Context, release.HelperSelfIdentity) ([]string, error) { return nil, nil }
	carried := nativeConfig(execution{relaunch: &relaunch{arguments: arguments, measure: measure}}, nil, nil)
	if carried.RelaunchArguments == nil || carried.MeasureSelf == nil {
		t.Fatal("a relaunch execution lost a launch capability", carried.RelaunchArguments != nil, carried.MeasureSelf != nil)
	}
	for name, in := range map[string]execution{
		"closed":                     {},
		"no measurement":             {relaunch: &relaunch{arguments: arguments}},
		"no argument capability":     {relaunch: &relaunch{measure: measure}},
		"empty relaunch capability":  {relaunch: &relaunch{}},
		"relaunch carried but unset": {relaunch: nil},
	} {
		c := nativeConfig(in, nil, nil)
		wantArgs, wantMeasure := in.relaunch != nil && in.relaunch.arguments != nil, in.relaunch != nil && in.relaunch.measure != nil
		if (c.RelaunchArguments != nil) != wantArgs || (c.MeasureSelf != nil) != wantMeasure {
			t.Fatalf("%s: wiring args=%v measure=%v", name, c.RelaunchArguments != nil, c.MeasureSelf != nil)
		}
	}
}

// The execution step logs its start before the first repository and its
// failure with the classified code; unbound inputs log nothing. The runtime's
// phase log writes to the same operation log.
func TestReleaseHelperLogExecutionOrder(t *testing.T) {
	request := closedHelperRequestFixtureParsed(t)
	milestone, err := executionapp.Milestones{}.New(context.Background(), request)
	if err != nil {
		t.Fatal(err)
	}
	t.Run("unbound", func(t *testing.T) {
		files := &recordFiles{bound: true}
		for _, in := range []execution{
			{files: files, readiness: &executionapp.Readiness{}},
			{files: files, milestone: milestone},
			{milestone: milestone, readiness: &executionapp.Readiness{}},
		} {
			if result, err := testService(updaternative.Installation{}).execute(context.Background(), in); result != nil || err == nil {
				t.Fatal("unbound execution accepted")
			}
		}
		requireRecords(t, files)
	})
	t.Run("journal-refused", func(t *testing.T) {
		files := &recordFiles{bound: true}
		request.Home = t.TempDir()
		in := execution{files: files, request: request, milestone: milestone, readiness: &executionapp.Readiness{}}
		if result, err := testService(updaternative.Installation{}).execute(context.Background(), in); result != nil || !errors.Is(err, release.JournalInvalid) {
			t.Fatal("journal without update custody accepted", result, err)
		}
		requireRecords(t, files, "execution_started:", "execution_failed:helper_failed")
	})
	t.Run("phase-log", func(t *testing.T) {
		files := &recordFiles{bound: true}
		config := nativeConfig(execution{files: files}, nil, nil)
		config.PhaseLog("prepared", "")
		config.PhaseLog("rolled_back", "predecessor_drain_unconfirmed")
		requireRecords(t, files, "prepared:", "rolled_back:predecessor_drain_unconfirmed")
	})
}

// scriptInstallation is a symbolic installation runtime: it opens owners that
// record their Close, and Install hands the callback no native runtime.
type scriptInstallation struct {
	client.UpdaterInstallation
	events                               *[]string
	journalErr, rejectionErr, installErr error
	journalClose, rejectionClose         error
	admission                            *repo.JournalAdmission
	config                               *client.UpdaterConfig
}

type scriptOwner struct {
	repo.HelperJournalRepository
	store.HelperTargetRejectionRepository
	name   string
	events *[]string
	err    error
}

func (o scriptOwner) Close() error { *o.events = append(*o.events, o.name+"-close"); return o.err }

func (i scriptInstallation) OpenJournal(_ context.Context, _ string, _ release.Operation, a repo.JournalAdmission) (repo.UpdaterJournal, error) {
	*i.events = append(*i.events, "journal")
	*i.admission = a
	if i.journalErr != nil {
		return nil, i.journalErr
	}
	return scriptOwner{name: "journal", events: i.events, err: i.journalClose}, nil
}

func (i scriptInstallation) OpenRejection(_ context.Context, _ client.UpdaterFiles, _ release.JournalDirectory, _ release.Operation, a repo.JournalAdmission, _ time.Time) (store.UpdaterRejection, error) {
	*i.events = append(*i.events, "rejection")
	if a != *i.admission {
		panic("a second admission")
	}
	if i.rejectionErr != nil {
		return nil, i.rejectionErr
	}
	return scriptOwner{name: "rejection", events: i.events, err: i.rejectionClose}, nil
}

func (i scriptInstallation) Install(ctx context.Context, c client.UpdaterConfig, fn func(client.UpdaterRuntime) error) error {
	*i.events = append(*i.events, "install")
	*i.config = c
	if i.installErr != nil {
		return i.installErr
	}
	return fn(nil)
}

// resultMilestone reports one Execute outcome.
type resultMilestone struct {
	capability.UpdaterMilestone
	result *capability.UpdaterResult
	err    error
	calls  *int
}

func (m resultMilestone) Execute(context.Context, client.UpdaterRuntime, capability.UpdaterReadiness) (*capability.UpdaterResult, error) {
	*m.calls++
	return m.result, m.err
}

// The execution step opens the journal, then the rejection repository, over
// ONE admission, runs Execute once inside the installation runtime, logs each
// step and the result, and closes both owners in reverse order. A close
// failure turns any result into an unknown failure.
func TestExecuteOpensOneAdmissionAndClosesEveryOwner(t *testing.T) {
	request := closedHelperRequestFixtureParsed(t)
	cause := errors.New("private")
	clean := &executionapp.Failure{Phase: "prepared", Code: "staged_changed"}
	for _, tc := range []struct {
		name            string
		script          scriptInstallation
		result          *capability.UpdaterResult
		executeErr      error
		events, records []string
		executes        int
		ok              bool
		unknown         bool
	}{
		{name: "success", result: &capability.UpdaterResult{Phase: "verified"}, events: []string{"journal", "rejection", "install", "rejection-close", "journal-close"},
			records: []string{"execution_started:", "journal_opened:", "rejection_opened:", "verified:"}, executes: 1, ok: true},
		{name: "result-code", result: &capability.UpdaterResult{Phase: "rolled_back", Code: "target_verification"}, events: []string{"journal", "rejection", "install", "rejection-close", "journal-close"},
			records: []string{"execution_started:", "journal_opened:", "rejection_opened:", "rolled_back:target_verification"}, executes: 1, ok: true},
		{name: "clean-refusal", executeErr: clean, events: []string{"journal", "rejection", "install", "rejection-close", "journal-close"},
			records: []string{"execution_started:", "journal_opened:", "rejection_opened:", "execution_failed:staged_changed"}, executes: 1},
		{name: "journal-refused", script: scriptInstallation{journalErr: cause}, events: []string{"journal"},
			records: []string{"execution_started:", "execution_failed:helper_failed"}},
		{name: "rejection-refused", script: scriptInstallation{rejectionErr: cause}, events: []string{"journal", "rejection", "journal-close"},
			records: []string{"execution_started:", "journal_opened:", "execution_failed:helper_failed"}},
		{name: "install-refused", script: scriptInstallation{installErr: cause}, events: []string{"journal", "rejection", "install", "rejection-close", "journal-close"},
			records: []string{"execution_started:", "journal_opened:", "rejection_opened:", "execution_failed:helper_failed"}},
		{name: "close-failure", script: scriptInstallation{journalClose: cause}, result: &capability.UpdaterResult{Phase: "verified"}, events: []string{"journal", "rejection", "install", "rejection-close", "journal-close"},
			records: []string{"execution_started:", "journal_opened:", "rejection_opened:", "verified:", "execution_failed:helper_failed"}, executes: 1, unknown: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var events []string
			var admission repo.JournalAdmission
			var config client.UpdaterConfig
			script := tc.script
			script.events, script.admission, script.config = &events, &admission, &config
			files := &recordFiles{bound: true, binding: release.JournalDirectory{Device: "1", Inode: "2", ParentDevice: "3", ParentInode: "4"}}
			executes := 0
			in := execution{files: files, request: request, milestone: resultMilestone{result: tc.result, err: tc.executeErr, calls: &executes}, readiness: "ready"}
			result, err := testService(script).execute(context.Background(), in)
			if !reflect.DeepEqual(events, tc.events) || executes != tc.executes {
				t.Fatalf("events %v executes %d", events, executes)
			}
			requireRecords(t, files, tc.records...)
			if tc.ok {
				if err != nil || result == nil || *result != *tc.result {
					t.Fatal(result, err)
				}
			} else if result != nil || err == nil {
				t.Fatal("a failed execution reported a result", result, err)
			}
			if tc.executeErr != nil && err != tc.executeErr {
				t.Fatal("the Milestone's own failure was not returned unchanged", err)
			}
			if tc.unknown && !uncertainOf(t, err) {
				t.Fatal("a close failure was certain", err)
			}
			if _, isWriter := admission.(*journalAdmission); !isWriter {
				t.Fatalf("admission %T", admission)
			}
			if executes == 1 && (config.Files != client.UpdaterFiles(files) || !sameRequest(config.Request, request) || config.Journal == nil || config.Rejection == nil) {
				t.Fatal("the runtime was not configured over the scope's owners")
			}
		})
	}
}
