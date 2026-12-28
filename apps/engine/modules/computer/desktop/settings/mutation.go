package settings

import (
	"cmp"
	"context"
	"sync"

	"github.com/legrch/farol/apps/engine/modules/computer/app/port"
	"github.com/legrch/farol/apps/engine/modules/computer/app/ports/capability"
	"github.com/legrch/farol/apps/engine/modules/computer/app/ports/client"
	"github.com/legrch/farol/apps/engine/modules/computer/app/ports/repo"
	"github.com/legrch/farol/apps/engine/modules/computer/app/ports/store"
	mutationsvc "github.com/legrch/farol/apps/engine/modules/computer/app/services/mutation"
	operationsvc "github.com/legrch/farol/apps/engine/modules/computer/app/services/operation"
	selftestsvc "github.com/legrch/farol/apps/engine/modules/computer/app/services/selftest"
	mutationct "github.com/legrch/farol/apps/engine/modules/computer/contracts/mutation"
	workspacect "github.com/legrch/farol/apps/engine/modules/computer/contracts/workspace"
	connector "github.com/legrch/farol/apps/engine/modules/computer/domain/connector"
	state "github.com/legrch/farol/apps/engine/modules/computer/domain/mutation"
	"github.com/legrch/farol/pkg/envelope"
)

// Mutation is the engine of the Settings edits over one root's approval and
// journal/native owner, as that root holds them now.
type Mutation struct {
	OwnerID, ProfileID, ComputerID string
	// Authority resolves the settings authority of a publication.
	Authority  func(context.Context, connector.Publication) (capability.CurrentOwnerApproval, error)
	Repository repo.MutationRepository
	Native     store.MutableWorkspace
	Digester   client.MutationDigester
	// Clock is the root's; Fallback serves a root without one.
	Clock, Fallback port.Clock
}

var _ capability.SettingsEngine = Mutation{}

// Qualified refuses a mutation owner without an identified root or without one
// of its write owners.
func Qualified(profileID, ownerID, computerID string, writes capability.MutationOwners) error {
	if !envelope.ValidID(profileID) || !envelope.ValidID(ownerID) || !envelope.ValidID(computerID) || writes.Repository == nil || writes.Native == nil || writes.Digester == nil {
		return workspacect.StoreUnavailable()
	}
	return nil
}

// Parent is the self-test parent admission retirement closes and Ledger the
// mutation owner's one record it freezes.
type (
	Parent interface {
		FreezeParent(context.Context, selftestsvc.FreezeParentCommand) (*selftestsvc.FreezeParentResult, error)
	}
	Ledger interface {
		Freeze(context.Context, operationsvc.FreezeCommand) (*operationsvc.FreezeResult, error)
	}
)

// Retire blocks new admissions before judging the actual owner. Pending or
// unknown publication and memory-only results cannot be replaced by a fresh
// journal owner, even if visible disk bytes later look complete. A known
// durable result remains observable after clean restart; delivery ACK is
// separate.
func Retire(ctx context.Context, parent Parent, ledger Ledger) error {
	// A parent that did not confirm its closure may still be running.
	stopped, err := parent.FreezeParent(ctx, selftestsvc.FreezeParentCommand{})
	unconfirmed := err != nil || stopped == nil || stopped.Busy
	out, err := ledger.Freeze(ctx, operationsvc.FreezeCommand{Unconfirmed: unconfirmed,
		Unknown: &mutationct.Failure{Code: "WORKSPACE_MUTATION_OUTCOME_UNKNOWN", Source: "operation-store", Retry: "never"}})
	if err != nil {
		return err
	}
	return out.Retired
}

func (m Mutation) selection(operation string, generation uint64) mutationsvc.OwnerSelection {
	return mutationsvc.OwnerSelection{OperationID: operation, OwnerID: m.OwnerID, ProfileID: m.ProfileID, ComputerID: m.ComputerID, ComputerGeneration: generation}
}

// Reader implements capability.SettingsEngine.
func (m Mutation) Reader(operation string, generation uint64) (repo.SettingsObserver, error) {
	reader, err := mutationsvc.NewOwnerObserver(m.selection(operation, generation), m.Repository)
	if err != nil {
		return nil, err
	}
	return retained{contract: mutationct.NewOwnerObservation(reader)}, nil
}

// Open implements capability.SettingsEngine.
func (m Mutation) Open(ctx context.Context, operation string, generation uint64, publication connector.Publication) (capability.SettingsExecution, error) {
	current, err := m.Authority(ctx, publication)
	if err != nil {
		return nil, err
	}
	service, err := mutationsvc.NewForOwnerExecution(ctx, m.selection(operation, generation), current, m.Repository, m.Native, m.Digester, &sync.Mutex{}, cmp.Or(m.Clock, m.Fallback))
	if err != nil {
		return nil, err
	}
	return execution{retained{contract: mutationct.NewOwnerExecution(service)}}, nil
}

// execution is the selected owner engine of one edit.
type execution struct{ retained }

// Observer implements capability.SettingsExecution.
func (e execution) Observer() repo.SettingsObserver { return e.retained }

// Execute implements capability.SettingsExecution.
func (e execution) Execute(ctx context.Context, workspace string, edit state.Edit) (*state.Outcome, error) {
	edits := make([]mutationct.TextEdit, len(edit.Edits))
	for i, v := range edit.Edits {
		edits[i] = mutationct.TextEdit{OldText: v.OldText, NewText: v.NewText}
	}
	return outcome(e.contract.Execute(ctx, mutationct.OwnerRequest{WorkspaceID: workspace,
		Operation: mutationct.Edit{RelativePath: edit.RelativePath, ExpectedSHA256: edit.ExpectedSHA256, Edits: edits}}))
}

// retained reads one original edit's outcome through its owner contract, the
// executed one or a read-only one. The record keeps it.
type retained struct{ contract *mutationct.OwnerContract }

// Observe implements repo.SettingsObserver.
func (r retained) Observe(ctx context.Context, q repo.SettingsObservation) (*state.Outcome, error) {
	return outcome(r.contract.Observe(ctx, mutationct.OwnerObservation{WorkspaceID: q.Workspace, RelativePath: q.Path}))
}

// outcome is the contract's answer as the edits judge it. No edit may be
// retried, so an answer whose failure says it may is none at all, whatever else
// it holds, and the edits refuse it as one that is not theirs.
func outcome(v *mutationct.OwnerResponse, err error) (*state.Outcome, error) {
	if err != nil || v == nil || v.Failure != nil && v.Failure.Retry != "never" {
		return nil, err
	}
	out := &state.Outcome{OperationID: v.OperationID, WorkspaceID: v.WorkspaceID, ComputerGeneration: v.ComputerGeneration, Phase: v.Phase, Publication: v.Publication}
	if r := v.Receipt; r != nil {
		out.Receipt = &state.EffectReceipt{Operation: r.Operation, RelativePath: r.RelativePath, Bytes: r.Bytes, Replacements: r.Replacements, BeforeSHA256: r.BeforeSHA256, AfterSHA256: r.AfterSHA256}
	}
	if f := v.Failure; f != nil {
		out.Failure = &state.OutcomeFailure{Code: f.Code, Source: f.Source}
	}
	return out, nil
}
