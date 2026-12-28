package mutation

import (
	"cmp"
	"context"

	"github.com/legrch/farol/apps/engine/modules/computer/app/port"
	"github.com/legrch/farol/apps/engine/modules/computer/app/ports/capability"
	"github.com/legrch/farol/apps/engine/modules/computer/app/ports/client"
	"github.com/legrch/farol/apps/engine/modules/computer/app/ports/repo"
	"github.com/legrch/farol/apps/engine/modules/computer/app/ports/store"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/authority"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/connector"
	state "github.com/legrch/farol/apps/engine/modules/computer/domain/mutation"
)

// Settings is the owner of the mutations as the Settings edits ask it: the
// owner engine over one root's approval and journal/native owner, as that root
// holds them now.
type Settings struct {
	OwnerID, ProfileID, ComputerID string
	// Authority resolves the settings authority of a publication.
	Authority  func(context.Context, connector.Publication) (capability.CurrentOwnerApproval, error)
	Repository repo.MutationRepository
	Native     store.MutableWorkspace
	Digester   client.MutationDigester
	// Gate gives each engine a lock of its own.
	Gate func() Gate
	// Clock is the root's; Fallback serves a root without one.
	Clock, Fallback port.Clock
}

var _ capability.SettingsEngine = Settings{}

func (o Settings) selection(operation string, generation uint64) OwnerSelection {
	return OwnerSelection{OperationID: operation, OwnerID: o.OwnerID, ProfileID: o.ProfileID, ComputerID: o.ComputerID, ComputerGeneration: generation}
}

// Reader implements capability.SettingsEngine.
func (o Settings) Reader(operation string, generation uint64) (repo.SettingsObserver, error) {
	reader, err := NewOwnerObserver(o.selection(operation, generation), o.Repository)
	if err != nil {
		return nil, err
	}
	return settingsObserver{reader}, nil
}

// Open implements capability.SettingsEngine.
func (o Settings) Open(ctx context.Context, operation string, generation uint64, publication connector.Publication) (capability.SettingsExecution, error) {
	current, err := o.Authority(ctx, publication)
	if err != nil {
		return nil, err
	}
	service, err := NewForOwnerExecution(ctx, o.selection(operation, generation), current, o.Repository, o.Native, o.Digester, o.Gate(), cmp.Or(o.Clock, o.Fallback))
	if err != nil {
		return nil, err
	}
	return settingsExecution{service}, nil
}

// settingsExecution is the selected owner engine of one edit.
type settingsExecution struct{ service *OwnerService }

// Observer implements capability.SettingsExecution.
func (e settingsExecution) Observer() repo.SettingsObserver { return settingsObserver{e.service} }

// Execute implements capability.SettingsExecution.
func (e settingsExecution) Execute(ctx context.Context, workspace string, edit state.Edit) (*state.Outcome, error) {
	edits := make([]TextEdit, len(edit.Edits))
	for i, v := range edit.Edits {
		edits[i] = TextEdit{OldText: v.OldText, NewText: v.NewText}
	}
	return settingsOutcome(e.service.Execute(ctx, OwnerCommand{WorkspaceID: workspace,
		Operation: Edit{RelativePath: edit.RelativePath, ExpectedSHA256: edit.ExpectedSHA256, Edits: edits}}))
}

// settingsObserver reads one original edit's outcome through its owner engine,
// the executed one or a read-only one. The record keeps it.
type settingsObserver struct {
	owner interface {
		Observe(context.Context, OwnerObservation) (*OwnerResult, error)
	}
}

// Observe implements repo.SettingsObserver.
func (r settingsObserver) Observe(ctx context.Context, q repo.SettingsObservation) (*state.Outcome, error) {
	return settingsOutcome(r.owner.Observe(ctx, OwnerObservation{WorkspaceID: q.Workspace, RelativePath: q.Path}))
}

// settingsOutcome is the engine's result as the edits judge it. No edit may be
// retried, so a result whose failure says it may is none at all, whatever else
// it holds, and the edits refuse it as one that is not theirs. No result
// without an error is an unknown outcome.
func settingsOutcome(v *OwnerResult, err error) (*state.Outcome, error) {
	if err != nil || v == nil {
		return nil, authority.Fail(Disclosed(err))
	}
	if v.Failure != nil && v.Failure.Retry != "never" {
		return nil, nil
	}
	out := &state.Outcome{OperationID: v.OperationID, WorkspaceID: v.WorkspaceID, ComputerGeneration: v.ComputerGeneration, Phase: v.Phase, Publication: v.Publication}
	if r := v.Receipt; r != nil {
		out.Receipt = &state.EffectReceipt{Operation: r.Operation, RelativePath: r.RelativePath, Bytes: r.Bytes, Replacements: r.Replacements, BeforeSHA256: cloneHash(r.BeforeSHA256), AfterSHA256: r.AfterSHA256}
	}
	if f := v.Failure; f != nil {
		out.Failure = &state.OutcomeFailure{Code: f.Code, Source: f.Source}
	}
	return out, nil
}
