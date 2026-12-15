package boot

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"reflect"
	"strconv"
	"strings"
	"testing"
	"time"

	releaseport "github.com/legrch/farol/modules/release/app/port"
	executionapp "github.com/legrch/farol/modules/release/app/services/execution"
	"github.com/legrch/farol/modules/release/app/services/processwait"
	"github.com/legrch/farol/modules/release/infra/native/helperroutes"
)

func TestReleaseHelperLogWritesSmallPhaseLines(t *testing.T) {
	dir := t.TempDir()
	operation, err := os.Open(dir)
	if err != nil {
		t.Fatal(err)
	}
	defer operation.Close()
	for _, phase := range []string{"waiting_for_exit", "new_installed", "rolled_back"} {
		writeReleaseHelperLog(operation, phase, "fixture_code")
	}
	data, err := os.ReadFile(filepath.Join(dir, "helper.log.jsonl"))
	if err != nil {
		t.Fatal(err)
	}
	lines := strings.Split(strings.TrimSpace(string(data)), "\n")
	if len(lines) != 3 || strings.Contains(string(data), dir) {
		t.Fatal(string(data))
	}
	for _, line := range lines {
		var value struct {
			Phase, Code, Timestamp string
			PID                    int
		}
		if err := json.Unmarshal([]byte(line), &value); err != nil {
			t.Fatal(err)
		}
		if _, err := time.Parse(time.RFC3339Nano, value.Timestamp); err != nil {
			t.Fatal(err)
		}
		if value.Phase == "" || value.Code != "fixture_code" || value.PID != os.Getpid() {
			t.Fatal(value)
		}
	}
}

func TestReleaseHelperLogRefusesSymlink(t *testing.T) {
	dir := t.TempDir()
	outside := filepath.Join(t.TempDir(), "untouched")
	if err := os.WriteFile(outside, []byte("unchanged"), 0600); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(outside, filepath.Join(dir, "helper.log.jsonl")); err != nil {
		t.Fatal(err)
	}
	operation, err := os.Open(dir)
	if err != nil {
		t.Fatal(err)
	}
	defer operation.Close()
	writeReleaseHelperLog(operation, "failed", "fixture")
	data, err := os.ReadFile(outside)
	if err != nil || string(data) != "unchanged" {
		t.Fatal(string(data), err)
	}
}

// helperLogDirectory is a disposable operation directory opened as the borrowed
// route the compositions log into.
func helperLogDirectory(t *testing.T) (string, *os.File) {
	t.Helper()
	dir := t.TempDir()
	operation, err := os.Open(dir)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = operation.Close() })
	return dir, operation
}

// helperLogRecords reads the log as "phase:code" in write order; every record
// names this process and a parseable UTC time, and nothing else.
func helperLogRecords(t *testing.T, dir string) []string {
	t.Helper()
	data, err := os.ReadFile(filepath.Join(dir, "helper.log.jsonl"))
	if errors.Is(err, os.ErrNotExist) {
		return nil
	}
	if err != nil {
		t.Fatal(err)
	}
	var records []string
	for _, line := range strings.Split(strings.TrimSuffix(string(data), "\n"), "\n") {
		var value map[string]any
		if err := json.Unmarshal([]byte(line), &value); err != nil {
			t.Fatal(err)
		}
		at, _ := value["timestamp"].(string)
		if _, err := time.Parse(time.RFC3339Nano, at); err != nil || !strings.HasSuffix(at, "Z") {
			t.Fatal("timestamp", line)
		}
		if pid, _ := value["pid"].(float64); int(pid) != os.Getpid() || len(value) != 4 {
			t.Fatal("record", line)
		}
		if !strings.HasPrefix(line, `{"phase":`) || !strings.Contains(line, `,"code":`) || !strings.Contains(line, `,"timestamp":`) || !strings.HasSuffix(line, `,"pid":`+strconv.Itoa(os.Getpid())+"}") {
			t.Fatal("field order", line)
		}
		records = append(records, value["phase"].(string)+":"+value["code"].(string))
	}
	return records
}

func requireHelperLog(t *testing.T, dir string, want ...string) {
	t.Helper()
	if got := helperLogRecords(t, dir); !reflect.DeepEqual(got, want) && !(len(got) == 0 && len(want) == 0) {
		t.Fatalf("log records\n got %q\nwant %q", got, want)
	}
}

// The closed composition logs only the execution recheck around the one
// Execute; it writes no record of its own for a pre-ACK refusal or a later
// custody failure.
func TestReleaseHelperLogClosedOrder(t *testing.T) {
	recheck := 0
	probe := newClosedHelperFixture(t)
	probe.execFn = func(context.Context, closedHelperExecution) (*executionapp.Result, error) {
		recheck = probe.checks
		return &executionapp.Result{Phase: "verified"}, nil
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
			f.execFn = func(context.Context, closedHelperExecution) (*executionapp.Result, error) {
				return nil, &executionapp.Failure{Phase: "new_installed", Code: "move_uncertain", Uncertain: true}
			}
		}, []string{"execution_recheck_started:", "execution_recheck_completed:"}},
		{"post-execute-fence", func(f *closedHelperFixture) { f.failCheck, f.checkErr = recheck+1, errors.New("private") }, []string{"execution_recheck_started:", "execution_recheck_completed:"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			dir, operation := helperLogDirectory(t)
			f := newClosedHelperFixture(t)
			f.routesFiles.Operation = operation
			tc.set(f)
			closedHelperEntryRun(t, f)
			requireHelperLog(t, dir, tc.want...)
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
	probe.execFn = func(context.Context, closedHelperExecution) (*executionapp.Result, error) {
		recheck = probe.checks
		return &executionapp.Result{Phase: "verified"}, nil
	}
	if _, exit := probe.entry(); exit != 0 || recheck == 0 {
		t.Fatal("control run", exit, recheck)
	}
	started := []string{"starting:", "waiting_for_exit:", "predecessor_exited:", "execution_recheck_started:"}
	for _, tc := range []struct {
		name string
		set  func(*liveHelperFixture, *liveHelperDependencies)
		want []string
	}{
		{"success", func(*liveHelperFixture, *liveHelperDependencies) {}, append(started, "execution_recheck_completed:")},
		{"routes-before-callback", func(f *liveHelperFixture, _ *liveHelperDependencies) {
			f.routesPreErr = &helperroutes.Error{Code: helperroutes.CodeChanged}
		}, nil},
		{"admission", func(f *liveHelperFixture, d *liveHelperDependencies) {
			d.admission = func(helperroutes.Files, releaseport.HelperRequest, []byte, time.Time) (liveHelperAdmission, error) {
				return nil, errors.New("private")
			}
		}, []string{"starting:", "failed:helper_failed"}},
		{"identity-refusal", func(f *liveHelperFixture, _ *liveHelperDependencies) {
			f.confirmErr = &processwait.Failure{Code: "process_reused"}
		}, []string{"starting:", "failed:helper_failed"}},
		{"readiness-refusal", func(f *liveHelperFixture, _ *liveHelperDependencies) {
			f.readyErr = &executionapp.Failure{Phase: "refused", Code: "operation_exists"}
		}, []string{"starting:", "failed:helper_failed"}},
		{"readiness-uncertain", func(f *liveHelperFixture, _ *liveHelperDependencies) {
			f.readyErr = &executionapp.Failure{Phase: "refused", Code: "operation_exists", Uncertain: true}
		}, []string{"starting:", "failed:operation_exists"}},
		{"wait", func(f *liveHelperFixture, _ *liveHelperDependencies) {
			f.waitErr = &processwait.Failure{Code: "process_running"}
		}, []string{"starting:", "waiting_for_exit:", "failed:helper_failed"}},
		{"quit", func(f *liveHelperFixture, _ *liveHelperDependencies) { f.quitErr = errors.New("private") }, []string{"starting:", "waiting_for_exit:", "failed:helper_failed"}},
		{"post-quit-fence", func(f *liveHelperFixture, _ *liveHelperDependencies) {
			f.failCheck, f.checkErr = 5, errors.New("private")
		}, []string{"starting:", "waiting_for_exit:", "failed:helper_failed"}},
		{"recheck", func(f *liveHelperFixture, _ *liveHelperDependencies) {
			f.failCheck, f.checkErr = recheck, &executionapp.Failure{Phase: "refused", Code: "lease_changed"}
		}, append(started, "execution_recheck_failed:lease_changed", "failed:lease_changed")},
		{"execution-clean-refusal", func(f *liveHelperFixture, _ *liveHelperDependencies) {
			f.execFn = func(context.Context, closedHelperExecution) (*executionapp.Result, error) {
				return nil, &executionapp.Failure{Phase: "prepared", Code: "staged_changed"}
			}
		}, append(started, "execution_recheck_completed:")},
		{"execution-uncertain", func(f *liveHelperFixture, _ *liveHelperDependencies) {
			f.execFn = func(context.Context, closedHelperExecution) (*executionapp.Result, error) {
				return nil, &executionapp.Failure{Phase: "new_installed", Code: "move_uncertain", Uncertain: true}
			}
		}, append(started, "execution_recheck_completed:", "failed:move_uncertain")},
		{"execution-native", func(f *liveHelperFixture, _ *liveHelperDependencies) {
			f.execFn = func(context.Context, closedHelperExecution) (*executionapp.Result, error) {
				return nil, &releaseport.HelperRecoveryFailure{Phase: "refused", Code: "digest"}
			}
		}, append(started, "execution_recheck_completed:", "failed:digest")},
		{"final-fence", func(f *liveHelperFixture, _ *liveHelperDependencies) {
			f.failCheck, f.checkErr = recheck+2, errors.New("private")
		}, append(started, "execution_recheck_completed:", "failed:helper_failed")},
	} {
		t.Run(tc.name, func(t *testing.T) {
			dir, operation := helperLogDirectory(t)
			f := newLiveHelperFixture(t)
			f.routesFiles.Operation = operation
			deps := f.deps()
			tc.set(f, &deps)
			liveHelperEntry(context.Background(), liveHelperFiles{}, time.Now().Add(10*time.Second), deps)
			requireHelperLog(t, dir, tc.want...)
		})
	}
}

// The execution step logs its start before the first repository and its
// failure with the classified code; unbound inputs log nothing. The runtime's
// phase log writes to the same operation log.
func TestReleaseHelperLogExecutionOrder(t *testing.T) {
	request := closedHelperRequestFixtureParsed(t)
	milestone, err := executionapp.NewMilestone(context.Background(), request)
	if err != nil {
		t.Fatal(err)
	}
	t.Run("unbound", func(t *testing.T) {
		dir, operation := helperLogDirectory(t)
		for _, in := range []closedHelperExecution{
			{files: helperroutes.Files{Operation: operation}, readiness: &executionapp.Readiness{}},
			{files: helperroutes.Files{Operation: operation}, milestone: milestone},
			{milestone: milestone, readiness: &executionapp.Readiness{}},
		} {
			if result, err := closedHelperExecute(context.Background(), in); result != nil || err == nil {
				t.Fatal("unbound execution accepted")
			}
		}
		requireHelperLog(t, dir)
	})
	t.Run("journal-refused", func(t *testing.T) {
		dir, operation := helperLogDirectory(t)
		request.Home = t.TempDir()
		in := closedHelperExecution{files: helperroutes.Files{Operation: operation}, request: request, milestone: milestone, readiness: &executionapp.Readiness{}}
		if result, err := closedHelperExecute(context.Background(), in); result != nil || !errors.Is(err, releaseport.JournalInvalid) {
			t.Fatal("journal without update custody accepted", result, err)
		}
		requireHelperLog(t, dir, "execution_started:", "execution_failed:helper_failed")
	})
	t.Run("phase-log", func(t *testing.T) {
		dir, operation := helperLogDirectory(t)
		config := closedHelperNativeConfig(closedHelperExecution{files: helperroutes.Files{Operation: operation}}, nil, nil)
		config.PhaseLog("prepared", "")
		config.PhaseLog("rolled_back", "predecessor_drain_unconfirmed")
		requireHelperLog(t, dir, "prepared:", "rolled_back:predecessor_drain_unconfirmed")
	})
}

// The log code is the first classified execution or native recovery code
// anywhere in the error graph, otherwise helper_failed.
func TestReleaseHelperLogCode(t *testing.T) {
	execution := &executionapp.Failure{Phase: "refused", Code: "operation_exists"}
	native := &releaseport.HelperRecoveryFailure{Phase: "refused", Code: "digest"}
	var typedNil *executionapp.Failure
	for _, tc := range []struct {
		err  error
		want string
	}{
		{nil, "helper_failed"},
		{errors.New("private"), "helper_failed"},
		{typedNil, "helper_failed"},
		{execution, "operation_exists"},
		{native, "digest"},
		{closedHelperFail(true, execution), "operation_exists"},
		{closedHelperFail(true, errors.New("private"), native), "digest"},
		{errors.Join(native, execution), "operation_exists"},
		{&closedHelperRefused{operationID: closedHelperEntryTestID, phase: "refused", code: "digest"}, "helper_failed"},
		{&executionapp.Failure{Phase: "refused", Code: "", Cause: native}, ""},
	} {
		if got := helperLogCode(tc.err); got != tc.want {
			t.Fatalf("helperLogCode(%v) = %q, want %q", tc.err, got, tc.want)
		}
	}
}

// The log refuses every leaf that is not this user's private single-link
// regular file and never follows or replaces one.
func TestReleaseHelperLogRefusesUnsafeLeaves(t *testing.T) {
	writeReleaseHelperLog(nil, "failed", "fixture") // Must not panic.
	for _, tc := range []struct {
		name  string
		setup func(t *testing.T, leaf string)
	}{
		{"group-readable", func(t *testing.T, leaf string) {
			if err := os.WriteFile(leaf, nil, 0600); err != nil {
				t.Fatal(err)
			}
			if err := os.Chmod(leaf, 0640); err != nil {
				t.Fatal(err)
			}
		}},
		{"hard-link", func(t *testing.T, leaf string) {
			other := filepath.Join(t.TempDir(), "other")
			if err := os.WriteFile(other, nil, 0600); err != nil {
				t.Fatal(err)
			}
			if err := os.Link(other, leaf); err != nil {
				t.Fatal(err)
			}
		}},
		{"directory", func(t *testing.T, leaf string) {
			if err := os.Mkdir(leaf, 0700); err != nil {
				t.Fatal(err)
			}
		}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			dir, operation := helperLogDirectory(t)
			leaf := filepath.Join(dir, "helper.log.jsonl")
			tc.setup(t, leaf)
			before, err := os.Lstat(leaf)
			if err != nil {
				t.Fatal(err)
			}
			writeReleaseHelperLog(operation, "failed", "fixture")
			after, err := os.Lstat(leaf)
			if err != nil || after.Size() != before.Size() || after.Mode() != before.Mode() {
				t.Fatal("unsafe leaf written or changed", before, after, err)
			}
		})
	}
	t.Run("created-private", func(t *testing.T) {
		dir, operation := helperLogDirectory(t)
		writeReleaseHelperLog(operation, "starting", "")
		info, err := os.Lstat(filepath.Join(dir, "helper.log.jsonl"))
		if err != nil || !info.Mode().IsRegular() || info.Mode().Perm() != 0600 {
			t.Fatal("log leaf", info, err)
		}
		requireHelperLog(t, dir, "starting:")
	})
}
