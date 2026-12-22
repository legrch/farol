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
	selftestsvc "github.com/legrch/farol/modules/computer/app/services/selftest"
	mutationct "github.com/legrch/farol/modules/computer/contracts/mutation"
	workspacect "github.com/legrch/farol/modules/computer/contracts/workspace"
	settingsdesktop "github.com/legrch/farol/modules/computer/desktop/settings"
	ledgerdomain "github.com/legrch/farol/modules/computer/domain/ledger"
	"github.com/legrch/farol/modules/computer/infra/filesystem"
	accessrepo "github.com/legrch/farol/modules/computer/infra/repos/access"
	mutationrepo "github.com/legrch/farol/modules/computer/infra/repos/mutation"
	systemclock "github.com/legrch/farol/pkg/clock"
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
	// ledger lock; the self-test service owns the self-test state that lock
	// guards and reaches it only through its own view.
	ledger   *operationsvc.Ledger[*settingsMutationOperation]
	selftest *selftestsvc.Service
}
type settingsMutationOperation struct {
	workspace, path string
	generation      uint64
	pending         bool
	settled         bool
	contract        *mutationct.OwnerContract
	connector       *mutationsvc.ConnectorService // the mutation attempt's engine once it finished
	mutation        *mutationsvc.Attempt
	process         *processsvc.Attempt
	stage           *selftestsvc.Attempt // the self-test scratch creation, set only by its admission
	connectorScope  bool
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
	if err := settingsLedger(s, computer); err != nil {
		return nil, workspacect.StoreUnavailable()
	}
	return s, nil
}

// settingsLedger builds the owner's one ledger and its self-test service:
// the self-test state first, which the ledger's rules read under its lock,
// then the ledger over its own lock and its root's claim set, then the
// service over its own view of that ledger.
func settingsLedger(s *SettingsMutationIngress, root *ComputerIngress) error {
	gate := func() selftestsvc.Gate { return &sync.Mutex{} }
	state, err := selftestsvc.NewState(gate)
	if err != nil {
		return err
	}
	s.ledger, err = operationsvc.NewLedger[*settingsMutationOperation](operationsvc.LedgerDependencies{Gate: new(sync.Mutex), Claims: root.operations,
		Staging: operationsvc.Staging{Ready: s.ledgerReady, Pending: state.Pending, Parent: state.Parent, Retire: state.Retire}})
	if err != nil {
		return err
	}
	view, err := operationsvc.NewView(s.ledger, operationsvc.Access[*settingsMutationOperation, *selftestsvc.Attempt]{
		Attempt: func(r *settingsMutationOperation) *selftestsvc.Attempt { return r.stage },
		New: func(a *selftestsvc.Attempt, run *computerport.RunToken) *settingsMutationOperation {
			return &settingsMutationOperation{workspace: a.Workspace(), path: a.Path(), generation: a.Generation(), pending: true, stage: a, run: run}
		},
		Owner: recordOwner, Failure: recordFailure, Fail: failRecord, Settle: settleRecord, Claim: root.claim})
	if err != nil {
		return err
	}
	s.selftest, err = selftestsvc.New(selftestsvc.Dependencies{State: state, Ledger: view, Gate: gate, Collectors: func(original string) []string { return selftestsvc.Collectors(original, desktop.ValidID) }, Valid: desktop.ValidID, AfterFunc: context.AfterFunc, Timers: systemclock.System{}})
	return err
}

// The ledger reads this with its lock held.
func (s *SettingsMutationIngress) ledgerReady() bool {
	return s.dependencies.repository != nil && s.dependencies.native != nil && s.dependencies.digester != nil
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
	result, err := settingsdesktop.MutationResult(operation, in.WorkspaceId, in.RelativePath, generation, out)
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
	edit := ledgerdomain.Edit{Workspace: in.WorkspaceId, Path: in.RelativePath, Generation: generation}
	read, err := s.ledger.ReadSettingsEdit(ctx, operationsvc.ReadSettingsEditQuery[*settingsMutationOperation]{OperationID: in.OperationId,
		Edit: edit,
		Read: func(r *settingsMutationOperation) { contract, failure = r.contract, r.failure }})
	if err != nil {
		return nil, mutationInvalid()
	}
	if read.Read == ledgerdomain.SettingsCrossed {
		return nil, mutationInvalid()
	}
	if read.Read == ledgerdomain.SettingsPending {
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
	result, err := settingsdesktop.MutationResult(in.OperationId, in.WorkspaceId, in.RelativePath, generation, out)
	if found && settledSettingsMutation(result, err) {
		_, _ = s.ledger.SettleSettingsEdit(ctx, operationsvc.SettleSettingsEditCommand[*settingsMutationOperation]{OperationID: in.OperationId, Edit: edit,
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
	parent, _ := s.selftest.FreezeParent(context.Background(), selftestsvc.FreezeParentCommand{})
	unconfirmed := parent.Busy
	out, err := s.ledger.Freeze(context.Background(), operationsvc.FreezeCommand{Unconfirmed: unconfirmed,
		Unknown: &mutationct.Failure{Code: "WORKSPACE_MUTATION_OUTCOME_UNKNOWN", Source: "operation-store", Retry: "never"}})
	if err != nil {
		return err
	}
	return out.Retired
}
