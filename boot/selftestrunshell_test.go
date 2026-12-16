package boot

import (
	"context"
	"errors"
	"sync/atomic"
	"testing"
	"time"

	selftestsvc "github.com/legrch/farol/modules/computer/app/services/selftest"
	ledgerdomain "github.com/legrch/farol/modules/computer/domain/ledger"
	stageinfra "github.com/legrch/farol/modules/computer/infra/stage"

	mutationsvc "github.com/legrch/farol/modules/computer/app/services/mutation"
	processsvc "github.com/legrch/farol/modules/computer/app/services/process"
	"github.com/legrch/farol/modules/computer/domain/mutation"
)

func TestSelfTestShellCheckPreservesUnknownCancellation(t *testing.T) {
	s, journal, native, _ := processWireFixture(t)
	check, err := newSelfTestShell(s, connectorSlotHandle(t, s), "work", "check-process", "check-call", "check-cancel", selftestsvc.ShellCancel)
	if err != nil {
		t.Fatal(err)
	}
	native.cancelErr = errors.New("synthetic lost acknowledgement")
	result := check.check(context.Background())
	if result.Status != "unknown" || result.Operation != "check-process" || result.Handle != native.Handle() || result.CancelOperation != "check-cancel" || native.spawns != 1 || native.cancels != 1 || journal.reserves != 1 {
		t.Fatal("lost original unknown", result)
	}
	native.cancelErr = nil
	_ = check.check(context.Background())
	if native.spawns != 1 || native.cancels != 1 || journal.reserves != 1 {
		t.Fatal("unknown operation repeated")
	}
}

func TestSelfTestRunShellKeepsOrdinaryAdmissionsFenced(t *testing.T) {
	s, journal, native, _ := processWireFixture(t)
	ledger := s.mutations
	withStaging(ledger, true, stageinfra.Fixture{}.Owner(), context.Background())
	const id = "00000000-0000-4000-8000-000000000001"
	run, err := ledger.beginSelfTestRun(context.Background(), id, "work")
	if err != nil {
		t.Fatal(err)
	}
	ledger.fixture().Records()[id] = &settingsMutationOperation{workspace: "work", path: mutation.ScratchPath(id), settled: true, run: run.Owner(), stage: selftestsvc.AttemptFixture{Created: true, Engine: &mutationsvc.OwnerService{}}.Attempt()}
	check, err := newSelfTestShell(s, connectorSlotHandle(t, s), "work", "check-process", "check-call", "check-cancel", selftestsvc.ShellCancel)
	if err != nil {
		t.Fatal(err)
	}
	native.cancelErr = errors.New("synthetic lost acknowledgement")
	result := check.owner.mutations.checkShellForRun(context.Background(), run, check)
	if result.Status != "unknown" || result.Handle != native.Handle() || native.spawns != 1 || native.cancels != 1 || journal.reserves != 1 {
		t.Fatalf("result %#v", result)
	}
	if repeat := check.owner.mutations.checkShellForRun(context.Background(), run, check); repeat.Status != "fail" || native.spawns != 1 || native.cancels != 1 {
		t.Fatal("unknown shell repeated", repeat)
	}
	if out, err := s.startProcess(context.Background(), connectorSlotHandle(t, s), "other-process", "other-call", native.selectLaunch); err == nil || out != nil || native.spawns != 1 {
		t.Fatal("ordinary shell crossed retained run fence")
	}
	ledger.fixture().Gate().Lock()
	process := ledger.fixture().Records()["check-process"]
	eligible := process != nil && ledgerdomain.StagingEligible(process.Entry())
	ledger.fixture().Gate().Unlock()
	if process == nil || eligible {
		t.Fatal("unknown process cannot settle cleanup")
	}
}

func TestSelfTestRunShellRefusesBeforeScratchCreation(t *testing.T) {
	s, journal, native, _ := processWireFixture(t)
	ledger := s.mutations
	withStaging(ledger, true, stageinfra.Fixture{}.Owner(), context.Background())
	const id = "00000000-0000-4000-8000-000000000001"
	run, err := ledger.beginSelfTestRun(context.Background(), id, "work")
	if err != nil {
		t.Fatal(err)
	}
	check, err := newSelfTestShell(s, connectorSlotHandle(t, s), "work", "check-process", "check-call", "check-cancel", selftestsvc.ShellQuick)
	if err != nil {
		t.Fatal(err)
	}
	result := check.owner.mutations.checkShellForRun(context.Background(), run, check)
	if result.Status != "fail" || native.spawns != 0 || journal.reserves != 0 {
		t.Fatal("shell admitted without scratch", result)
	}
	if err := selftestsvc.AbandonFixture(run); err != nil {
		t.Fatal(err)
	}
}

func TestSelfTestRunCannotAuthorizeAnotherShellScope(t *testing.T) {
	s, journal, native, _ := processWireFixture(t)
	ledger := s.mutations
	withStaging(ledger, true, stageinfra.Fixture{}.Owner(), context.Background())
	const id = "00000000-0000-4000-8000-000000000001"
	run, err := ledger.beginSelfTestRun(context.Background(), id, "work")
	if err != nil {
		t.Fatal(err)
	}
	ledger.fixture().Gate().Lock()
	editRun(run, func(f *selftestsvc.RunFixture) { f.Active = true })
	ledger.fixture().Gate().Unlock()
	for _, request := range []connectorShellRequest{
		{WorkspaceID: "other", RelativeCwd: ".", Command: "pwd"},
		{WorkspaceID: "work", RelativeCwd: "other", Command: "pwd"},
		{WorkspaceID: "work", RelativeCwd: ".", Command: "pwd", Write: true},
	} {
		out, err := s.startQualifiedShellForRun(context.Background(), connectorSlotHandle(t, s), connectorEndpointOf(t, s).opened(t).Execution, "other-process", "call", request, native.selectShell, run)
		if err == nil || out != nil || native.spawns != 0 || journal.reserves != 0 {
			t.Fatal("other scope admitted", request)
		}
	}
	ledger.fixture().Gate().Lock()
	editRun(run, func(f *selftestsvc.RunFixture) { f.Active = false })
	ledger.fixture().Gate().Unlock()
	if err := selftestsvc.AbandonFixture(run); err != nil {
		t.Fatal(err)
	}
}

type observedDeadlineContext struct {
	context.Context
	done    chan struct{}
	until   time.Time
	expired atomic.Bool
}

func (c *observedDeadlineContext) Deadline() (time.Time, bool) { return c.until, true }
func (c *observedDeadlineContext) Done() <-chan struct{}       { return c.done }
func (c *observedDeadlineContext) Err() error {
	if c.expired.Load() {
		return context.DeadlineExceeded
	}
	return nil
}
func (c *observedDeadlineContext) expire() {
	c.expired.Store(true)
	close(c.done)
}

func TestSelfTestShellCheckDeadlineIsUnknown(t *testing.T) {
	s, journal, native, _ := processWireFixture(t)
	check, err := newSelfTestShell(s, connectorSlotHandle(t, s), "work", "check-process", "check-call", "check-cancel", selftestsvc.ShellQuick)
	if err != nil {
		t.Fatal(err)
	}
	// Expire after the first observation, when Start and its handle are known.
	// A wall-clock deadline can expire before Start on a loaded race runner.
	ctx := &observedDeadlineContext{Context: context.Background(), done: make(chan struct{}), until: time.Now().Add(time.Minute)}
	native.afterRead = ctx.expire
	result := check.check(ctx)
	if result.Status != "unknown" || result.Code == "" || result.Handle != native.Handle() || native.spawns != 1 || journal.reserves != 1 {
		t.Fatal("deadline promoted", result)
	}
}

func TestSelfTestShellCheckReadFailureDoesNotSettleStartedProcess(t *testing.T) {
	s, journal, native, _ := processWireFixture(t)
	check, err := newSelfTestShell(s, connectorSlotHandle(t, s), "work", "check-process", "check-call", "check-cancel", selftestsvc.ShellQuick)
	if err != nil {
		t.Fatal(err)
	}
	native.readErr = errors.New("synthetic read refusal")
	result := check.check(context.Background())
	if result.Status != "unknown" || result.Handle != native.Handle() || native.spawns != 1 || journal.reserves != 1 {
		t.Fatal("read failure misclassified", result)
	}
}

func TestSelfTestGitVersionUsesOneReadOnlyConfinedCommand(t *testing.T) {
	s, journal, native, _ := processWireFixture(t)
	check, err := newSelfTestShell(s, connectorSlotHandle(t, s), "work", "git-check", "git-call", "git-unused-cancel", selftestsvc.ShellGitVersion)
	if err != nil {
		t.Fatal(err)
	}
	started, err := check.start(context.Background())
	if err != nil || started == nil || native.spawns != 1 || journal.reserves != 1 || len(native.requests) != 1 {
		t.Fatal("Git check did not start once", started, err, native.spawns, journal.reserves)
	}
	request := native.requests[0]
	if request.Command != "git --version" || request.Write || request.WorkspaceID != "work" || request.RelativeCwd != "." {
		t.Fatal("Git check widened its scope", request)
	}
	if _, err := check.start(context.Background()); err == nil || native.spawns != 1 {
		t.Fatal("original Git check was repeated", err)
	}
}

func TestSelfTestGitVersionOutputIsBoundedAndNotRepositoryProof(t *testing.T) {
	for _, value := range []string{"git version 2.45.0\n", "git version 2.39.3 (Apple Git-145)\n"} {
		if !validSelfTestGitVersion([]byte(value)) {
			t.Fatal("valid version refused", value)
		}
	}
	for _, value := range []string{"", "git version \n", "git version unknown\n", "git version 2\nprivate\n", "git version 2\x00\n", "git version 2"} {
		if validSelfTestGitVersion([]byte(value)) {
			t.Fatal("invalid version accepted", value)
		}
	}
	tooLong := append([]byte("git version 2"), make([]byte, 512)...)
	tooLong = append(tooLong, '\n')
	if validSelfTestGitVersion(tooLong) || validSelfTestGitVersion([]byte{'g', 'i', 't', ' ', 'v', 'e', 'r', 's', 'i', 'o', 'n', ' ', '2', 0xff, '\n'}) {
		t.Fatal("oversized or malformed output accepted")
	}
}

func TestSelfTestGitVersionReportsOnlyConfirmedBoundedOutput(t *testing.T) {
	for _, scenario := range []string{"success", "bad-output", "unconfirmed-group"} {
		t.Run(scenario, func(t *testing.T) {
			s, _, native, _ := processWireFixture(t)
			zero := 0
			native.terminal, native.terminalCode = true, &zero
			native.supervisor, native.groupGone = processsvc.SupervisorExited, scenario != "unconfirmed-group"
			native.stdoutData, native.stderrData = []byte("git version 2.45.0\n"), []byte{}
			if scenario == "bad-output" {
				native.stdoutData = []byte("unexpected output\n")
			}
			check, err := newSelfTestShell(s, connectorSlotHandle(t, s), "work", "git-check", "git-call", "git-unused-cancel", selftestsvc.ShellGitVersion)
			if err != nil {
				t.Fatal(err)
			}
			out := check.check(context.Background())
			close(native.completed)
			want := map[string]string{"success": "pass", "bad-output": "fail", "unconfirmed-group": "unknown"}[scenario]
			if out.Status != want || native.spawns != 1 {
				t.Fatal("Git outcome misclassified", scenario, out)
			}
		})
	}
}
