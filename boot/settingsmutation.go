package boot

import (
	"context"
	"encoding/json"
	"errors"
	"strconv"
	"sync"

	wire "github.com/legrch/farol/gen/desktop/v1"
	computerport "github.com/legrch/farol/modules/computer/app/port"
	mutationsvc "github.com/legrch/farol/modules/computer/app/services/mutation"
	operationsvc "github.com/legrch/farol/modules/computer/app/services/operation"
	processsvc "github.com/legrch/farol/modules/computer/app/services/process"
	mutationct "github.com/legrch/farol/modules/computer/contracts/mutation"
	workspacect "github.com/legrch/farol/modules/computer/contracts/workspace"
	ledgerdomain "github.com/legrch/farol/modules/computer/domain/ledger"
	"github.com/legrch/farol/modules/computer/infra/filesystem"
	accessrepo "github.com/legrch/farol/modules/computer/infra/repos/access"
	mutationrepo "github.com/legrch/farol/modules/computer/infra/repos/mutation"
	"github.com/legrch/farol/transport/desktop"
)

// SettingsMutationIngress composes a qualified exclusive journal/native owner.
// Its bounded operation ledger also owns prepared external connector attempts;
// closing a connector must not discard their uncertainty or retirement fences.
// It never provisions/migrates storage or translates legacy Settings Task IDs.
// NativeRuntime owns this journal only in a qualified version 2 profile.
// The host route and legacy writer cutover have separate acceptance gates.
type SettingsMutationIngress struct {
	computer     *ComputerIngress
	dependencies computerMutationDependencies
	// The operation ledger owns the records, their admission state and the one
	// ledger lock. The self-test fields below stay here until P9 and are
	// guarded by that lock: read or change them only inside a ledger Scope.
	ledger           *operationsvc.Ledger[*settingsMutationOperation]
	stagePending     bool
	stageDone        chan struct{}
	stageClosed      bool
	stageLifetime    context.Context
	stageBaseline    bool
	stageOwner       *computerStageOwner
	selfTestRun      *selfTestRunLease
	selfTestParent   selfTestParentGate
	scratchPreflight chan struct{} // Standalone original call, including approval refresh.
}
type settingsMutationOperation struct {
	workspace, path string
	generation      uint64
	pending         bool
	settled         bool
	contract        *mutationct.OwnerContract
	scratch         *mutationsvc.OwnerService
	scratchDone     chan struct{}                 // Original attempt, including terminal publication.
	connector       *mutationsvc.ConnectorService // the mutation attempt's engine once it finished
	mutation        *mutationsvc.Attempt
	process         *processsvc.Attempt
	connectorScope  bool
	stageScratch    bool                   // Set only by the trusted self-test admission owner.
	scratchCreated  bool                   // The original creation was completed and durable.
	stageAttempted  bool                   // Sticky once the original staging attempt is entered.
	run             *computerport.RunToken // the self-test run the record keeps
	failure         error
}

func NewSettingsMutationIngress(computer *ComputerIngress, journal *mutationrepo.Repository, native *filesystem.Mutable) (*SettingsMutationIngress, error) {
	if journal == nil || native == nil {
		return nil, workspacect.StoreUnavailable()
	}
	return settingsMutationIngress(computer, computerMutationDependencies{repository: journal, native: native, digester: filesystem.Digester{}})
}
func settingsMutationIngress(computer *ComputerIngress, d computerMutationDependencies) (*SettingsMutationIngress, error) {
	if computer == nil || !desktop.ValidID(computer.peer.ProfileId) || !desktop.ValidID(computer.ownerID) || !desktop.ValidID(computer.computerID) || d.repository == nil || d.native == nil || d.digester == nil {
		return nil, workspacect.StoreUnavailable()
	}
	s := &SettingsMutationIngress{computer: computer, dependencies: d}
	var err error
	s.ledger, err = settingsLedger(s, computer.operations)
	if err != nil {
		return nil, workspacect.StoreUnavailable()
	}
	return s, nil
}

// settingsLedger builds the owner's one ledger: its own lock, its root's
// claim set, and the self-test state it reads under that lock.
func settingsLedger(s *SettingsMutationIngress, claims *operationsvc.Service) (*operationsvc.Ledger[*settingsMutationOperation], error) {
	return operationsvc.NewLedger[*settingsMutationOperation](operationsvc.LedgerDependencies{Gate: new(sync.Mutex), Claims: claims,
		Staging: operationsvc.Staging{Ready: s.ledgerReady, Pending: s.stagingHeld, Parent: s.selfTestParent.disposition, Retire: s.retireStaging}})
}

// lockLedger takes the ledger lock for the paths still in boot.
func (s *SettingsMutationIngress) lockLedger() *operationsvc.Scope[*settingsMutationOperation] {
	return s.ledger.Enter()
}

// The ledger reads these with its lock held.
func (s *SettingsMutationIngress) ledgerReady() bool {
	return s.dependencies.repository != nil && s.dependencies.native != nil && s.dependencies.digester != nil
}
func (s *SettingsMutationIngress) stagingHeld() bool {
	return s.stagePending || s.selfTestRun != nil || s.scratchPreflight != nil
}

// retireStaging abandons a run that admitted nothing, then reports the
// self-test work still held; the ledger calls it once, when it freezes.
func (s *SettingsMutationIngress) retireStaging(entry func(string) ledgerdomain.Entry) bool {
	if s.selfTestRun != nil {
		s.selfTestRun.abandonUnstartedLocked(entry)
	}
	return s.stagingHeld()
}

// Finish ends the record's pending attempt; the ledger calls it with its lock held.
func (r *settingsMutationOperation) Finish(o ledgerdomain.Outcome) {
	phase := o.Phase()
	r.failure, r.pending, r.settled = o.Failure, phase == ledgerdomain.Pending, phase == ledgerdomain.Settled
	r.connector = r.mutation.Service()
}
func (s *SettingsMutationIngress) selection(operation string, generation uint64) mutationsvc.OwnerSelection {
	return mutationsvc.OwnerSelection{OperationID: operation, OwnerID: s.computer.ownerID, ProfileID: s.computer.peer.ProfileId, ComputerID: s.computer.computerID, ComputerGeneration: generation}
}
func (s *SettingsMutationIngress) edit(ctx context.Context, operation string, in wire.ComputerSettingsEditRequest) (*wire.ComputerSettingsMutationResponse, error) {
	if s == nil || ctx == nil || ctx.Err() != nil || !desktop.ValidID(operation) || desktop.ValidateValue("ComputerSettingsEditRequest", in) != nil || len(in.Edits) < 1 || len(in.Edits) > 256 {
		return nil, mutationInvalid()
	}
	// Refuse before renewal can wait on root.effects held by recovery Open.
	// Recheck atomically with inserting the operation below.
	early, err := s.ledger.CheckSettingsEdit(ctx, operationsvc.CheckSettingsEditQuery{})
	if err != nil || early.Refusal != ledgerdomain.Admitted {
		return nil, errors.New("settings_mutation_attempt_consumed")
	}
	if err := s.computer.refreshCurrentApproval(ctx); err != nil {
		return nil, err
	}
	raw, err := json.Marshal(in)
	if err != nil || len(raw) > 512*1024 {
		return nil, mutationInvalid()
	}
	generation, err := strconv.ParseUint(in.Publication.Generation, 10, 64)
	if err != nil || generation > 9007199254740991 {
		return nil, mutationInvalid()
	}
	// One ledger critical section rechecks every exclusion, the ceiling
	// included, and inserts the pending record; the claim follows outside it.
	// A refused claim leaves the record settled with that refusal.
	record := &settingsMutationOperation{workspace: in.WorkspaceId, path: in.RelativePath, generation: generation, pending: true}
	admitted, err := s.ledger.AdmitSettingsEdit(ctx, operationsvc.AdmitSettingsEditCommand[*settingsMutationOperation]{OperationID: operation, Record: record})
	if err != nil {
		return nil, err
	}
	if admitted.Refusal != ledgerdomain.Admitted {
		return nil, errors.New("settings_mutation_attempt_consumed")
	}
	finish := func(contract *mutationct.OwnerContract, err error, settled bool) {
		_, _ = admitted.Admission.Finish(ctx, operationsvc.FinishCommand[*settingsMutationOperation]{Outcome: ledgerdomain.Outcome{Failure: err, Settled: settled},
			Retain: func(r *settingsMutationOperation) { r.contract = contract }})
	}
	edits := make([]mutationct.TextEdit, len(in.Edits))
	for i, e := range in.Edits {
		edits[i] = mutationct.TextEdit{OldText: e.OldText, NewText: e.NewText}
	}
	request := mutationct.OwnerRequest{WorkspaceID: in.WorkspaceId, Operation: mutationct.Edit{RelativePath: in.RelativePath, ExpectedSHA256: in.ExpectedSHA256, Edits: edits}}
	if err = mutationct.ValidateOwnerRequest(request); err != nil {
		finish(nil, err, true)
		return nil, err
	}
	current, err := s.computer.settingsAuthority(ctx, in.Publication)
	if err != nil {
		finish(nil, err, true)
		return nil, err
	}
	var clock computerport.Clock = s.computer.clock
	if clock == nil {
		clock = accessrepo.Clock{}
	}
	service, err := mutationsvc.NewForOwnerExecution(ctx, s.selection(operation, generation), current, s.dependencies.repository, s.dependencies.native, s.dependencies.digester, &sync.Mutex{}, clock)
	if err != nil {
		finish(nil, err, true)
		return nil, err
	}
	contract := mutationct.NewOwnerExecution(service)
	out, err := contract.Execute(ctx, request)
	if err != nil {
		finish(contract, err, false)
		return nil, err
	}
	result, err := settingsMutationResult(operation, in.WorkspaceId, in.RelativePath, generation, out)
	finish(contract, err, settledSettingsMutation(result, err))
	return result, err
}
func (s *SettingsMutationIngress) observe(ctx context.Context, in wire.ComputerSettingsMutationRead) (*wire.ComputerSettingsMutationResponse, error) {
	if s == nil || ctx == nil || ctx.Err() != nil || desktop.ValidateValue("ComputerSettingsMutationRead", in) != nil {
		return nil, mutationInvalid()
	}
	generation, err := strconv.ParseUint(in.ComputerGeneration, 10, 64)
	if err != nil || generation > 9007199254740991 {
		return nil, mutationInvalid()
	}
	var contract *mutationct.OwnerContract
	var failure error
	read, err := s.ledger.ReadSettingsEdit(ctx, operationsvc.ReadSettingsEditQuery[*settingsMutationOperation]{OperationID: in.OperationId,
		Edit: ledgerdomain.Edit{Workspace: in.WorkspaceId, Path: in.RelativePath, Generation: generation},
		Read: func(r *settingsMutationOperation) { contract, failure = r.contract, r.failure }})
	if err != nil {
		return nil, mutationInvalid()
	}
	switch read.Read {
	case ledgerdomain.SettingsCrossed:
		return nil, mutationInvalid()
	case ledgerdomain.SettingsPending:
		return nil, &mutationct.Failure{Code: "COMPUTER_MUTATION_IN_PROGRESS", Source: "operation-store", Retry: "never"}
	}
	found := read.Found
	if contract == nil {
		if found {
			return nil, failure
		}
		// Rejoin observes the exact original identity only. No current write
		// publication/lease or original mutation text is required or recreated.
		reader, err := mutationsvc.NewOwnerObserver(s.selection(in.OperationId, generation), s.dependencies.repository)
		if err != nil {
			return nil, err
		}
		contract = mutationct.NewOwnerObservation(reader)
	}
	out, err := contract.Observe(ctx, mutationct.OwnerObservation{WorkspaceID: in.WorkspaceId, RelativePath: in.RelativePath})
	if err != nil {
		return nil, err
	}
	result, err := settingsMutationResult(in.OperationId, in.WorkspaceId, in.RelativePath, generation, out)
	if found && settledSettingsMutation(result, err) {
		_, _ = s.ledger.SettleSettingsEdit(ctx, operationsvc.SettleSettingsEditCommand[*settingsMutationOperation]{OperationID: in.OperationId,
			Settle: func(r *settingsMutationOperation) { r.settled = true }})
	}
	return result, err
}

func settledSettingsMutation(result *wire.ComputerSettingsMutationResponse, err error) bool {
	return err == nil && result != nil && result.Publication == "durable" && (result.Phase == "completed" || result.Phase == "failed")
}

// freezeForRetirement blocks new admissions before judging this actual owner.
// Pending/unknown publication and memory-only results cannot be replaced by a
// fresh journal owner, even if visible disk bytes later look complete. A known
// durable result remains observable after clean restart; delivery ACK is separate.
func (s *SettingsMutationIngress) freezeForRetirement() error {
	if s == nil {
		return nil
	}
	unconfirmed := s.selfTestParent.freeze()
	out, err := s.ledger.Freeze(context.Background(), operationsvc.FreezeCommand{Unconfirmed: unconfirmed,
		Unknown: &mutationct.Failure{Code: "WORKSPACE_MUTATION_OUTCOME_UNKNOWN", Source: "operation-store", Retry: "never"}})
	if err != nil {
		return err
	}
	return out.Retired
}
