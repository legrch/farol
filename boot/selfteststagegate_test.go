package boot

import (
	"context"
	"errors"
	"testing"

	processsvc "github.com/legrch/farol/modules/computer/app/services/process"
	mutationct "github.com/legrch/farol/modules/computer/contracts/mutation"
	"github.com/legrch/farol/modules/computer/domain/mutation"
)

func TestStagingRequiresDescendantEvidenceForPriorWritableProcess(t *testing.T) {
	terminal := &processsvc.TerminalResult{Intent: processsvc.Intent{Seal: processsvc.Seal{Write: true}}, Observation: processsvc.Observation{GroupCleanup: processsvc.CleanupConfirmed, DescendantCleanup: processsvc.CleanupUnverified}}
	prior := &settingsMutationOperation{settled: true, process: processsvc.Fixture{Result: terminal, Publication: "durable"}.Attempt()}
	if stagingPriorEligible(prior) {
		t.Fatal("group-only settlement authorized scratch staging")
	}
	const id = "00000000-0000-4000-8000-000000000001"
	ledger := withLedger(&SettingsMutationIngress{stageBaseline: true, stageOwner: &computerStageOwner{}, stageLifetime: context.Background()}, map[string]*settingsMutationOperation{
		id:      {stageScratch: true, pending: true, path: mutation.ScratchPath(id)},
		"prior": prior,
	})
	if lease, err := ledger.beginSelfTestStage(context.Background(), id); err == nil || lease != nil || ledger.stagePending {
		t.Fatal("group-only prior process crossed the staging gate")
	}
	terminal.Observation.DescendantCleanup = processsvc.CleanupConfirmed
	if !stagingPriorEligible(prior) {
		t.Fatal("fully confirmed process was refused")
	}
	processsvc.Edit(prior.process, func(f *processsvc.Fixture) { f.Publication = "" })
	if stagingPriorEligible(prior) {
		t.Fatal("unconfirmed terminal publication authorized staging")
	}
	processsvc.Edit(prior.process, func(f *processsvc.Fixture) { f.Publication = "durable" })
	terminal.Observation.DescendantCleanup = processsvc.CleanupUnverified
	terminal.Intent.Seal.Write = false
	if !stagingPriorEligible(prior) {
		t.Fatal("settled read-only process was treated as writable")
	}
}

func TestStagingRefusesPriorUnsettledFileMutation(t *testing.T) {
	for _, record := range []*settingsMutationOperation{{pending: true}, {settled: false}} {
		if stagingPriorEligible(record) {
			t.Fatal("unsettled file mutation authorized staging")
		}
	}
	if !stagingPriorEligible(&settingsMutationOperation{settled: true}) {
		t.Fatal("settled file mutation blocked staging")
	}
}

func TestCleanupRequiresConfirmedTestOwnedDescendants(t *testing.T) {
	run := &selfTestRunLease{}
	terminal := &processsvc.TerminalResult{Intent: processsvc.Intent{Seal: processsvc.Seal{Write: false}}, Observation: processsvc.Observation{GroupCleanup: processsvc.CleanupConfirmed, DescendantCleanup: processsvc.CleanupUnverified}}
	prior := &settingsMutationOperation{settled: true, selfTestRun: run, process: processsvc.Fixture{Result: terminal, Publication: "durable"}.Attempt()}
	if !stagingPriorEligible(prior) || cleanupPriorEligible(prior, run) {
		t.Fatal("group-only settlement allowed removal after test-owned shell")
	}
	terminal.Observation.DescendantCleanup = processsvc.CleanupConfirmed
	if !cleanupPriorEligible(prior, run) {
		t.Fatal("confirmed test-owned process refused")
	}
	terminal.Observation.DescendantCleanup = processsvc.CleanupUnverified
	prior.selfTestRun = nil
	if !cleanupPriorEligible(prior, run) {
		t.Fatal("unrelated read-only process changed staging policy")
	}
}

func TestScratchReservationBlocksFileMutationBeforeEffect(t *testing.T) {
	s, _, journal, native, _ := connectorMutationFixture(t)
	s.mutations.fixture().Records()["scratch"] = &settingsMutationOperation{stageScratch: true, pending: true}
	if out, err := s.mutate(context.Background(), connectorSlotHandle(t, s), "write", "call", connectorWriteFixture()); err == nil || out != nil || journal.admits != 0 || native.calls != 0 {
		t.Fatal("connector mutation crossed scratch reservation", out, err)
	}
	owner, _, ownerJournal, ownerNative, in := settingsEditFixture(t)
	owner.fixture().Records()["scratch"] = &settingsMutationOperation{stageScratch: true, pending: true}
	if out, err := owner.edit(context.Background(), "edit", in); err == nil || out != nil || ownerJournal.admits != 0 || ownerNative.calls != 0 {
		t.Fatal("settings mutation crossed scratch reservation", out, err)
	}
}

func TestStageGateNeverClaimsAdmissionWithoutEvidence(t *testing.T) {
	for _, ledger := range []*SettingsMutationIngress{
		withLedger(&SettingsMutationIngress{}, nil),
		withLedger(&SettingsMutationIngress{stageBaseline: true}, nil),
		withLedger(&SettingsMutationIngress{stageOwner: &computerStageOwner{}}, nil),
		withLedger(&SettingsMutationIngress{stageBaseline: true, stageOwner: &computerStageOwner{}}, nil),
	} {
		called := false
		if err := ledger.withSelfTestStage(context.Background(), "00000000-0000-4000-8000-000000000001", func(context.Context, int, NativeRoot) error { called = true; return nil }, func(err error) error { return err }); err == nil || called || ledger.stagePending {
			t.Fatal("stage admitted without evidence")
		}
	}
}

func TestStageRetirementPreservesUnconfirmedOutcome(t *testing.T) {
	ledger := withLedger(&SettingsMutationIngress{stagePending: true}, nil)
	var failure *mutationct.Failure
	if err := ledger.freezeForRetirement(); !errors.As(err, &failure) || failure.Code != "WORKSPACE_MUTATION_OUTCOME_UNKNOWN" || failure.Retry != "never" {
		t.Fatal("stage retirement was promoted to settled", err)
	}
	if err := ledger.freezeForRetirement(); !errors.As(err, &failure) || !ledger.fixture().State().Frozen {
		t.Fatal("retirement lost sticky result", err)
	}
}
