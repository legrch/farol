package computerroot_test

import (
	"context"
	"errors"
	"testing"

	"github.com/legrch/farol/apps/engine/modules/computer/app/port"
	processsvc "github.com/legrch/farol/apps/engine/modules/computer/app/services/process"
	selftestsvc "github.com/legrch/farol/apps/engine/modules/computer/app/services/selftest"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/authority"
	ledgerdomain "github.com/legrch/farol/apps/engine/modules/computer/domain/ledger"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/mutation"
	processdomain "github.com/legrch/farol/apps/engine/modules/computer/domain/process"
	mutationct "github.com/legrch/farol/apps/engine/modules/computer/inbound/peers/mutation"
	processct "github.com/legrch/farol/apps/engine/modules/computer/inbound/peers/process"
	workspacect "github.com/legrch/farol/apps/engine/modules/computer/inbound/peers/workspace"
	stageinfra "github.com/legrch/farol/apps/engine/modules/computer/infra/stage"
)

func TestStagingRequiresDescendantEvidenceForPriorWritableProcess(t *testing.T) {
	terminal := &processsvc.TerminalResult{Intent: processdomain.Intent{Seal: processsvc.Seal{Write: true}}, Observation: processsvc.Observation{GroupCleanup: processdomain.CleanupConfirmed, DescendantCleanup: processdomain.CleanupUnverified}}
	prior := &settingsMutationOperation{Settled: true, Process: processsvc.Fixture{Result: terminal, Publication: "durable"}.Attempt()}
	if ledgerdomain.StagingEligible(prior.Entry()) {
		t.Fatal("group-only settlement authorized scratch staging")
	}
	const id = "00000000-0000-4000-8000-000000000001"
	ledger := withStagingLedger(true, stageinfra.Fixture{}.Owner(), context.Background(), map[string]*settingsMutationOperation{
		id:      {Pending: true, Path: mutation.ScratchPath(id), Stage: selftestsvc.AttemptFixture{}.Attempt()},
		"prior": prior,
	})
	if lease, err := ledger.beginSelfTestStage(context.Background(), id); err == nil || lease != nil || ledger.staging().StagePending() {
		t.Fatal("group-only prior process crossed the staging gate")
	}
	terminal.Observation.DescendantCleanup = processdomain.CleanupConfirmed
	if !ledgerdomain.StagingEligible(prior.Entry()) {
		t.Fatal("fully confirmed process was refused")
	}
	processsvc.Edit(prior.Process, func(f *processsvc.Fixture) { f.Publication = "" })
	if ledgerdomain.StagingEligible(prior.Entry()) {
		t.Fatal("unconfirmed terminal publication authorized staging")
	}
	processsvc.Edit(prior.Process, func(f *processsvc.Fixture) { f.Publication = "durable" })
	terminal.Observation.DescendantCleanup = processdomain.CleanupUnverified
	terminal.Intent.Seal.Write = false
	if !ledgerdomain.StagingEligible(prior.Entry()) {
		t.Fatal("settled read-only process was treated as writable")
	}
}

func TestStagingRefusesPriorUnsettledFileMutation(t *testing.T) {
	for _, record := range []*settingsMutationOperation{{Pending: true}, {Settled: false}} {
		if ledgerdomain.StagingEligible(record.Entry()) {
			t.Fatal("unsettled file mutation authorized staging")
		}
	}
	if !ledgerdomain.StagingEligible((&settingsMutationOperation{Settled: true}).Entry()) {
		t.Fatal("settled file mutation blocked staging")
	}
}

func TestCleanupRequiresConfirmedTestOwnedDescendants(t *testing.T) {
	run := &selfTestRunLease{}
	terminal := &processsvc.TerminalResult{Intent: processdomain.Intent{Seal: processsvc.Seal{Write: false}}, Observation: processsvc.Observation{GroupCleanup: processdomain.CleanupConfirmed, DescendantCleanup: processdomain.CleanupUnverified}}
	prior := &settingsMutationOperation{Settled: true, Run: run.Owner(), Process: processsvc.Fixture{Result: terminal, Publication: "durable"}.Attempt()}
	if !ledgerdomain.StagingEligible(prior.Entry()) || ledgerdomain.CleanupEligible(prior.Entry(), prior.Run == run.Owner()) {
		t.Fatal("group-only settlement allowed removal after test-owned shell")
	}
	terminal.Observation.DescendantCleanup = processdomain.CleanupConfirmed
	if !ledgerdomain.CleanupEligible(prior.Entry(), prior.Run == run.Owner()) {
		t.Fatal("confirmed test-owned process refused")
	}
	terminal.Observation.DescendantCleanup = processdomain.CleanupUnverified
	prior.Run = nil
	if !ledgerdomain.CleanupEligible(prior.Entry(), prior.Run == run.Owner()) {
		t.Fatal("unrelated read-only process changed staging policy")
	}
}

func TestScratchReservationBlocksFileMutationBeforeEffect(t *testing.T) {
	s, _, journal, native, _ := connectorMutationFixture(t)
	s.mutations().fixture().Put("scratch", &settingsMutationOperation{Pending: true, Stage: selftestsvc.AttemptFixture{}.Attempt()})
	if out, err := s.mutate(context.Background(), connectorSlotHandle(t, s), "write", "call", connectorWriteFixture()); err == nil || out != nil || journal.admits != 0 || native.calls != 0 {
		t.Fatal("connector mutation crossed scratch reservation", out, err)
	}
	owner, _, ownerJournal, ownerNative, in := settingsEditFixture(t)
	owner.fixture().Put("scratch", &settingsMutationOperation{Pending: true, Stage: selftestsvc.AttemptFixture{}.Attempt()})
	if out, err := owner.edit(context.Background(), "edit", in); err == nil || out != nil || ownerJournal.admits != 0 || ownerNative.calls != 0 {
		t.Fatal("settings mutation crossed scratch reservation", out, err)
	}
}

func TestStageGateNeverClaimsAdmissionWithoutEvidence(t *testing.T) {
	for _, ledger := range []*SettingsMutationIngress{
		withLedger(&SettingsMutationIngress{}, nil),
		withStagingLedger(true, nil, nil, nil),
		withStagingLedger(false, stageinfra.Fixture{}.Owner(), nil, nil),
		withStagingLedger(true, stageinfra.Fixture{}.Owner(), nil, nil),
	} {
		called := false
		if err := ledger.withSelfTestStage(context.Background(), "00000000-0000-4000-8000-000000000001", func(context.Context, int, port.Root) error { called = true; return nil }, func(err error) error { return err }); err == nil || called || ledger.staging().StagePending() {
			t.Fatal("stage admitted without evidence")
		}
	}
}

func TestStageRetirementPreservesUnconfirmedOutcome(t *testing.T) {
	ledger := withLedger(&SettingsMutationIngress{}, nil)
	ledger.staging().SetStagePending(true)
	var failure *authority.Failure
	if err := ledger.freezeForRetirement(); !errors.As(err, &failure) || failure.Code != "WORKSPACE_MUTATION_OUTCOME_UNKNOWN" || failure.Retry != "never" {
		t.Fatal("stage retirement was promoted to settled", err)
	}
	if err := ledger.freezeForRetirement(); !errors.As(err, &failure) || !ledger.fixture().State().Frozen {
		t.Fatal("retirement lost sticky result", err)
	}
}

// Each held self-test state, read under the ledger lock, against every
// admission that consults it. Pinned before the state leaves boot: the move
// keeps which admissions each state refuses and how retirement judges it.
func TestSelfTestHeldStateAgainstEveryAdmission(t *testing.T) {
	const id = "00000000-0000-4000-8000-000000000001"
	for _, scenario := range []struct {
		name     string
		hold     func(t *testing.T, s *SettingsMutationIngress)
		want     string
		isolated string
	}{
		{"idle", func(*testing.T, *SettingsMutationIngress) {},
			"run:ok parent:ok staging:false recovery:settled mutate:ok retire:ok", "settings:ok effects:some process:ok effects:some"},
		{"stage pending", func(_ *testing.T, s *SettingsMutationIngress) {
			underLedgerGate(s, func() { s.staging().SetStagePending(true) })
		},
			"run:refused parent:ok staging:true recovery:pending_operation mutate:COMPUTER_MUTATION_IN_PROGRESS retire:WORKSPACE_MUTATION_OUTCOME_UNKNOWN", "settings:other settings_mutation_attempt_consumed effects:none process:PROCESS_UNAVAILABLE/refused/never effects:none"},
		{"stage closed", func(_ *testing.T, s *SettingsMutationIngress) {
			underLedgerGate(s, func() { s.staging().SetStageClosed(true) })
		},
			"run:refused parent:refused staging:false recovery:settled mutate:ok retire:ok", "settings:ok effects:some process:ok effects:some"},
		{"unstarted run", func(t *testing.T, s *SettingsMutationIngress) {
			if _, err := s.beginSelfTestRun(context.Background(), id, "work"); err != nil {
				t.Fatal(err)
			}
		}, "run:refused parent:ok staging:true recovery:pending_operation mutate:COMPUTER_MUTATION_IN_PROGRESS retire:ok", "settings:other settings_mutation_attempt_consumed effects:none process:PROCESS_UNAVAILABLE/refused/never effects:none"},
		{"active run", func(t *testing.T, s *SettingsMutationIngress) {
			run, err := s.beginSelfTestRun(context.Background(), id, "work")
			if err != nil {
				t.Fatal(err)
			}
			underLedgerGate(s, func() {
				editRun(run, func(f *selftestsvc.RunFixture) { f.Active, f.CallDone = true, make(chan struct{}) })
			})
		}, "run:refused parent:ok staging:true recovery:pending_operation mutate:COMPUTER_MUTATION_IN_PROGRESS retire:WORKSPACE_MUTATION_OUTCOME_UNKNOWN", "settings:other settings_mutation_attempt_consumed effects:none process:PROCESS_UNAVAILABLE/refused/never effects:none"},
		{"scratch preflight", func(_ *testing.T, s *SettingsMutationIngress) {
			underLedgerGate(s, func() { s.staging().SetPreflight(make(chan struct{})) })
		},
			"run:refused parent:ok staging:true recovery:pending_operation mutate:COMPUTER_MUTATION_IN_PROGRESS retire:WORKSPACE_MUTATION_OUTCOME_UNKNOWN", "settings:other settings_mutation_attempt_consumed effects:none process:PROCESS_UNAVAILABLE/refused/never effects:none"},
	} {
		t.Run(scenario.name, func(t *testing.T) {
			connector, _, _, _, _ := connectorMutationFixture(t)
			s := connector.mutations()
			withStaging(s, true, stageinfra.Fixture{}.Owner(), context.Background())
			scenario.hold(t, s)
			code := func(err error) string {
				var failure *mutationct.Failure
				var retired *authority.Failure
				switch {
				case err == nil:
					return "ok"
				case errors.As(err, &failure):
					return failure.Code
				case errors.As(err, &retired):
					return retired.Code
				default:
					return "other " + err.Error()
				}
			}
			got := "run:"
			if run, err := s.beginSelfTestRun(context.Background(), "00000000-0000-4000-8000-000000000002", "work"); err == nil {
				got += "ok"
				if err := s.abandonSelfTestRun(run); err != nil {
					t.Fatal(err)
				}
			} else {
				got += "refused"
			}
			_, cancel := context.WithCancel(context.Background())
			defer cancel()
			if s.beginSelfTestParent("parent", cancel) {
				got += " parent:ok"
				finishParent(s.selftest, false)
			} else {
				got += " parent:refused"
			}
			s.fixture().Gate().Lock()
			got += " staging:" + map[bool]string{false: "false", true: "true"}[s.fixture().ScratchPending()]
			got += " recovery:" + string(s.fixture().Disposition(false))
			s.fixture().Gate().Unlock()
			_, err := connector.mutate(context.Background(), connectorSlotHandle(t, connector), "write", "call", connectorWriteFixture())
			got += " mutate:" + code(err)
			got += " retire:" + code(s.freezeForRetirement())
			if got != scenario.want {
				t.Fatalf("held state changed\n got %s\nwant %s", got, scenario.want)
			}
			if got := heldStateIsolatedAdmissions(t, scenario.hold); got != scenario.isolated {
				t.Fatalf("held state changed an isolated admission\n got %s\nwant %s", got, scenario.isolated)
			}
		})
	}
}

// heldStateIsolatedAdmissions holds one self-test state on two independent
// fixtures and tries a Settings edit on the first and a connector process
// start on the second. Each reports its exact classification and whether it
// changed the claim set, journal admissions or native calls.
func heldStateIsolatedAdmissions(t *testing.T, hold func(*testing.T, *SettingsMutationIngress)) string {
	t.Helper()
	classify := func(err error) string {
		var mutation *mutationct.Failure
		var process *processct.Failure
		var workspace *workspacect.Failure
		switch {
		case err == nil:
			return "ok"
		case errors.As(err, &mutation):
			return mutation.Code + "/" + mutation.Source + "/" + mutation.Retry
		case errors.As(err, &process):
			return process.Code + "/" + process.Outcome + "/" + process.Retry
		case errors.As(err, &workspace):
			return workspace.Code + "/" + workspace.Retry
		default:
			return "other " + err.Error()
		}
	}
	effects := func(changed bool) string { return map[bool]string{false: "none", true: "some"}[changed] }

	settings, _, journal, native, edit := settingsEditFixture(t)
	withStaging(settings, true, stageinfra.Fixture{}.Owner(), context.Background())
	hold(t, settings)
	claims, admits, calls := operationClaims(settings.computer), journal.admits, native.calls
	_, err := settings.edit(context.Background(), "held-settings-edit", edit)
	got := "settings:" + classify(err) + " effects:" + effects(operationClaims(settings.computer) != claims || journal.admits != admits || native.calls != calls)

	process, processJournal, processNative, _ := processWireFixture(t)
	withStaging(process.mutations(), true, stageinfra.Fixture{}.Owner(), context.Background())
	hold(t, process.mutations())
	request := connectorShellRequest{WorkspaceID: "work", RelativeCwd: ".", Command: "synthetic command"}
	current := connectorEndpointOf(t, process).opened(t).Execution
	claims, reserves, spawns := operationClaims(process.root), processJournal.reserves, processNative.spawns
	_, err = process.startQualifiedShell(context.Background(), connectorSlotHandle(t, process), current, "held-process", "held-call", request, processNative.selectShell)
	got += " process:" + classify(err) + " effects:" + effects(operationClaims(process.root) != claims || processJournal.reserves != reserves || processNative.spawns != spawns)
	return got
}

// underLedgerGate changes self-test state with the ledger lock held, as its
// owners do.
func underLedgerGate(s *SettingsMutationIngress, change func()) {
	s.fixture().Gate().Lock()
	defer s.fixture().Gate().Unlock()
	change()
}
