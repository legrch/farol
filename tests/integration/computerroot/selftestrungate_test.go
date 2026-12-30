package computerroot_test

import (
	"context"
	"errors"
	"testing"
	"time"

	selftestsvc "github.com/legrch/farol/apps/engine/modules/computer/app/services/selftest"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/authority"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/mutation"
	workspacect "github.com/legrch/farol/apps/engine/modules/computer/inbound/peers/workspace"
	stageinfra "github.com/legrch/farol/apps/engine/modules/computer/infra/stage"
)

func runGateFixture() *SettingsMutationIngress {
	return withStagingLedger(true, stageinfra.Fixture{}.Owner(), context.Background(), nil)
}

func TestSelfTestRunFenceReservesBeforeEffectsAndAbandonsOnlyUnstarted(t *testing.T) {
	const id = "00000000-0000-4000-8000-000000000001"
	s := runGateFixture()
	run, err := s.beginSelfTestRun(context.Background(), id, "work")
	if err != nil || run == nil || !s.fixture().ScratchPending() {
		t.Fatal("run did not reserve its fence", err)
	}
	if second, err := s.beginSelfTestRun(context.Background(), id, "work"); err == nil || second != nil {
		t.Fatal("concurrent run admitted")
	}
	if err := selftestsvc.AbandonFixture(run); err != nil || s.fixture().ScratchPending() {
		t.Fatal("unstarted run did not release", err)
	}
	if err := selftestsvc.AbandonFixture(run); err == nil {
		t.Fatal("stale token released a run")
	}
}

func TestSelfTestRunBindsOriginalStageAndRetainsAdmittedAttempt(t *testing.T) {
	const id = "00000000-0000-4000-8000-000000000001"
	s := runGateFixture()
	run, err := s.beginSelfTestRun(context.Background(), id, "work")
	if err != nil {
		t.Fatal(err)
	}
	record := &settingsMutationOperation{Workspace: "work", Path: mutation.ScratchPath(id), Pending: true, Stage: selftestsvc.AttemptFixture{}.Attempt()}
	s.fixture().Put(id, record)
	if lease, err := s.beginSelfTestStageForWorkspace(context.Background(), id, "work"); err == nil || lease != nil {
		t.Fatal("stage accepted without the original token")
	}
	record.Run = run.Owner()
	lease, err := s.beginSelfTestStageForWorkspace(context.Background(), id, "work")
	if err != nil {
		t.Fatal("original stage refused", err)
	}
	lease.Release()
	if err := selftestsvc.AbandonFixture(run); err == nil || !s.fixture().ScratchPending() {
		t.Fatal("admitted operation lost its fence")
	}
	var unknown *authority.Failure
	if err := s.freezeForRetirement(); !errors.As(err, &unknown) || unknown.Code != "WORKSPACE_MUTATION_OUTCOME_UNKNOWN" {
		t.Fatal("retirement hid the unfinished run", err)
	}
}

func TestSelfTestRunFenceRejectsOrdinaryAdmissions(t *testing.T) {
	const id = "00000000-0000-4000-8000-000000000001"
	connector, _, journal, native, _ := connectorMutationFixture(t)
	ledger := connector.mutations()
	withStaging(ledger, true, stageinfra.Fixture{}.Owner(), context.Background())
	run, err := ledger.beginSelfTestRun(context.Background(), id, "work")
	if err != nil {
		t.Fatal(err)
	}
	if out, err := connector.mutate(context.Background(), connectorSlotHandle(t, connector), "write", "call", connectorWriteFixture()); err == nil || out != nil || journal.admits != 0 || native.calls != 0 {
		t.Fatal("ordinary mutation crossed run fence", out, err)
	}
	if err := selftestsvc.AbandonFixture(run); err != nil {
		t.Fatal(err)
	}
	process, processJournal, processNative, _ := processWireFixture(t)
	ledger = process.mutations()
	withStaging(ledger, true, stageinfra.Fixture{}.Owner(), context.Background())
	run, err = ledger.beginSelfTestRun(context.Background(), id, "work")
	if err != nil {
		t.Fatal(err)
	}
	if out, err := process.startProcess(context.Background(), connectorSlotHandle(t, process), "process", "call", processNative.selectLaunch); err == nil || out != nil || processJournal.reserves != 0 || processNative.selects != 0 {
		t.Fatal("ordinary shell crossed run fence", out, err)
	}
	if err := selftestsvc.AbandonFixture(run); err != nil {
		t.Fatal(err)
	}
}

func TestSelfTestRunCancellationAbandonsOnlyBeforeAdmission(t *testing.T) {
	const id = "00000000-0000-4000-8000-000000000001"
	s := runGateFixture()
	ctx, cancel := context.WithCancel(context.Background())
	run, err := s.beginSelfTestRun(ctx, id, "work")
	if err != nil {
		t.Fatal(err)
	}
	cancel()
	select {
	case <-run.Released():
	case <-time.After(time.Second):
		t.Fatal("unstarted cancelled run retained its fence")
	}
	s.fixture().Gate().Lock()
	retained := s.staging().Run()
	s.fixture().Gate().Unlock()
	if retained != nil {
		t.Fatal("cancelled unstarted run was not released")
	}
}

func TestSelfTestRunRetirementDistinguishesUnstartedAndActive(t *testing.T) {
	const id = "00000000-0000-4000-8000-000000000001"
	s := runGateFixture()
	run, err := s.beginSelfTestRun(context.Background(), id, "work")
	if err != nil {
		t.Fatal(err)
	}
	if err := s.freezeForRetirement(); err != nil || s.staging().Run() != nil {
		t.Fatal("unstarted run produced an unknown outcome", err)
	}
	select {
	case <-run.Released():
	default:
		t.Fatal("unstarted run was not released")
	}
	s = runGateFixture()
	run, err = s.beginSelfTestRun(context.Background(), id, "work")
	if err != nil {
		t.Fatal(err)
	}
	s.fixture().Gate().Lock()
	editRun(run, func(f *selftestsvc.RunFixture) { f.Active = true })
	editRun(run, func(f *selftestsvc.RunFixture) { f.CallDone = make(chan struct{}) })
	s.fixture().Gate().Unlock()
	var unknown *authority.Failure
	if err := s.freezeForRetirement(); !errors.As(err, &unknown) || unknown.Code != "WORKSPACE_MUTATION_OUTCOME_UNKNOWN" || s.staging().Run() != run {
		t.Fatal("active call was treated as unstarted", err)
	}
}

func TestSelfTestRunCloseJoinsAttemptBeforeStageBegins(t *testing.T) {
	const id = "00000000-0000-4000-8000-000000000001"
	s := runGateFixture()
	run, err := s.beginSelfTestRun(context.Background(), id, "work")
	if err != nil {
		t.Fatal(err)
	}
	s.fixture().Gate().Lock()
	attemptDone := make(chan struct{})
	s.fixture().Put(id, &settingsMutationOperation{Workspace: "work", Path: mutation.ScratchPath(id), Pending: true, Run: run.Owner(), Stage: selftestsvc.AttemptFixture{Done: attemptDone}.Attempt()})
	s.fixture().Gate().Unlock()
	s.closeSelfTestStageAdmission()
	joined := make(chan struct{})
	go func() { s.waitSelfTestStage(); close(joined) }()
	select {
	case <-joined:
		t.Fatal("close returned before the admitted attempt")
	case <-time.After(20 * time.Millisecond):
	}
	close(attemptDone)
	select {
	case <-joined:
	case <-time.After(time.Second):
		t.Fatal("close did not join completed attempt")
	}
	if !s.fixture().ScratchPending() {
		t.Fatal("cancelled admitted run lost its fence")
	}
}

func TestStageCloseJoinsStandaloneScratchBeforeStageBegins(t *testing.T) {
	s := runGateFixture()
	done := make(chan struct{})
	s.fixture().Put("original", &settingsMutationOperation{Pending: true, Stage: selftestsvc.AttemptFixture{Done: done}.Attempt()})
	s.closeSelfTestStageAdmission()
	joined := make(chan struct{})
	go func() { s.waitSelfTestStage(); close(joined) }()
	select {
	case <-joined:
		t.Fatal("close returned before the original standalone scratch attempt")
	case <-time.After(20 * time.Millisecond):
	}
	close(done)
	select {
	case <-joined:
	case <-time.After(time.Second):
		t.Fatal("close did not join standalone scratch")
	}
}

// beginSelfTestRun and abandonSelfTestRun open and abandon one run of the
// ingress's self-test service directly, outside any plan.
func (s *SettingsMutationIngress) beginSelfTestRun(ctx context.Context, operation, workspace string) (*selfTestRunLease, error) {
	if s == nil {
		return nil, workspacect.StoreUnavailable()
	}
	out, err := s.selftest.BeginRun(ctx, selftestsvc.BeginRunCommand{OperationID: operation, Workspace: workspace})
	if err != nil {
		return nil, workspacect.StoreUnavailable()
	}
	return out.Run, nil
}

// abandonSelfTestRun never removes a fixture or settles a journal entry. A
// run that reached admission retains its fence until an actual cleanup owner
// exists.
func (s *SettingsMutationIngress) abandonSelfTestRun(run *selfTestRunLease) error {
	if s == nil || run == nil {
		return workspacect.StoreUnavailable()
	}
	if _, err := selftestsvc.ForRun(s.selftest, run).AbandonRun(context.Background(), selftestsvc.AbandonRunCommand{}); err != nil {
		return workspacect.StoreUnavailable()
	}
	return nil
}
