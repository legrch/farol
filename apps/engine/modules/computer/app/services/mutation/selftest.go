package mutation

import (
	"context"

	"github.com/legrch/farol/apps/engine/modules/computer/app/port"
	"github.com/legrch/farol/apps/engine/modules/computer/app/ports/capability"
	"github.com/legrch/farol/apps/engine/modules/computer/app/ports/client"
	"github.com/legrch/farol/apps/engine/modules/computer/app/ports/repo"
	"github.com/legrch/farol/apps/engine/modules/computer/app/ports/store"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/connector"
	state "github.com/legrch/farol/apps/engine/modules/computer/domain/mutation"
)

// SelfTest is the owner of the mutations as the self-test asks it for its
// scratch folder: the ordinary owner engine over one root's identity, approval,
// journal and native owners.
type SelfTest struct {
	OwnerID, ProfileID, ComputerID string
	// Renew refreshes the current approval; Authority resolves the settings
	// authority of a publication.
	Renew      func(context.Context) error
	Authority  func(context.Context, connector.Publication) (capability.CurrentOwnerApproval, error)
	Repository repo.MutationRepository
	Digester   client.MutationDigester
	// Gate gives each engine a lock of its own.
	Gate func() Gate
	// Clock is the root's; Fallback serves a root without one.
	Clock, Fallback port.Clock
}

var _ capability.SelfTestScratches = SelfTest{}

func (o SelfTest) selection(operation string, generation uint64) OwnerSelection {
	return OwnerSelection{OperationID: operation, OwnerID: o.OwnerID, ProfileID: o.ProfileID, ComputerID: o.ComputerID, ComputerGeneration: generation}
}

// Authorize renews the approval before it reads the authority of publication.
func (o SelfTest) Authorize(ctx context.Context, operation string, publication connector.Publication) (capability.SelfTestEngines, error) {
	if err := o.Renew(ctx); err != nil {
		return nil, err
	}
	current, err := o.Authority(ctx, publication)
	if err != nil {
		return nil, err
	}
	clock := o.Clock
	if clock == nil {
		clock = o.Fallback
	}
	return func(ctx context.Context, generation uint64, native store.MutableWorkspace) (capability.SelfTestEngine, error) {
		service, err := NewForOwnerExecution(ctx, o.selection(operation, generation), current, o.Repository, native, o.Digester, o.Gate(), clock)
		if err != nil {
			return nil, err
		}
		return scratchEngine{service}, nil
	}, nil
}

// Observe reads the original owner identity only. It does not allocate a new
// lease, alter the historical record or dispatch another effect.
func (o SelfTest) Observe(ctx context.Context, operation string, generation uint64, workspace, path string) (*client.SelfTestScratch, error) {
	observer, err := NewOwnerObserver(o.selection(operation, generation), o.Repository)
	if err != nil {
		return nil, err
	}
	return scratchAnswer(observer.Observe(ctx, OwnerObservation{WorkspaceID: workspace, RelativePath: path}))
}

// scratchEngine is the owner engine of one scratch operation.
type scratchEngine struct{ service *OwnerService }

func (e scratchEngine) Create(ctx context.Context, workspace string, stage store.StagedMutableWorkspace) (*client.SelfTestScratch, error) {
	return scratchAnswer(e.service.CreateScratch(ctx, workspace, stage))
}

func (e scratchEngine) Observe(ctx context.Context, workspace, path string) (*client.SelfTestScratch, error) {
	return scratchAnswer(e.service.Observe(ctx, OwnerObservation{WorkspaceID: workspace, RelativePath: path}))
}

func (e scratchEngine) Remove(ctx context.Context, workspace string, worker store.ScratchCleanupWorkspace) (*client.SelfTestRemoval, error) {
	return removalAnswer(e.service.CleanupScratch(ctx, workspace, worker))
}

func (e scratchEngine) RemoveFile(ctx context.Context, workspace string, inventory state.ScratchFileInventory, directory store.ScratchDirectoryCustody, file store.ScratchFileCustody, worker store.ScratchFileCleanupWorkspace) (*client.SelfTestRemoval, error) {
	return removalAnswer(e.service.CleanupScratchFile(ctx, workspace, inventory, directory, file, worker))
}

// failureCode is a recorded failure's code, empty for none.
func failureCode(f *Failure) string {
	if f == nil {
		return ""
	}
	return f.Code
}

// scratchAnswer is the owner engine's result as the self-test reads it, beside
// its error.
func scratchAnswer(out *OwnerResult, err error) (*client.SelfTestScratch, error) {
	if out == nil {
		return nil, err
	}
	answer := &client.SelfTestScratch{OperationID: out.OperationID, WorkspaceID: out.WorkspaceID, ComputerGeneration: out.ComputerGeneration,
		Phase: out.Phase, Publication: out.Publication, Receipt: out.Receipt != nil, Scratch: out.Scratch, FailureCode: failureCode(out.Failure)}
	if out.Receipt != nil {
		answer.Directory = out.Receipt.Directory
	}
	return answer, err
}

// removalAnswer is the engine's cleanup result as the self-test reads it,
// beside its error.
func removalAnswer(out *ScratchCleanupResult, err error) (*client.SelfTestRemoval, error) {
	if out == nil {
		return nil, err
	}
	return &client.SelfTestRemoval{Phase: out.Phase, Publication: out.Publication, FailureCode: failureCode(out.Failure)}, err
}

// SelfTestSlot is the owner of the mutations as the self-test asks it for the
// files of one connector slot. Connector is read at each call.
type SelfTestSlot struct {
	Connector func() *Connector
	Slot      capability.Slot
}

var _ capability.SelfTestFiles = SelfTestSlot{}

// Mutate makes one write or edit: a write carries no expected digest, an edit
// exactly one text edit.
func (s SelfTestSlot) Mutate(ctx context.Context, operation, call string, r client.SelfTestFileInput, run capability.SelfTestRun) (*client.SelfTestOutcome, error) {
	return fileAnswer(s.Connector().Mutate(ctx, MutateCommand{Slot: s.Slot, OperationID: operation, CallID: call,
		Request: ConnectorCommand{WorkspaceID: r.WorkspaceID, Operation: fileOperation(r)},
		Run:     &Run{Workspace: run.Workspace, OperationID: run.OperationID, Owner: run.Owner, Native: run.Native, Generation: run.Generation, Bound: run.Bound, Owns: run.Owns}}))
}

func fileOperation(r client.SelfTestFileInput) Operation {
	if r.Edit {
		return Edit{RelativePath: r.RelativePath, ExpectedSHA256: r.ExpectedSHA256, Edits: []TextEdit{{OldText: r.OldText, NewText: r.NewText}}}
	}
	return Write{RelativePath: r.RelativePath, Content: r.Content}
}

// Observe reads operation's durable outcome for path.
func (s SelfTestSlot) Observe(ctx context.Context, operation, workspace, path string) (*client.SelfTestOutcome, error) {
	return fileAnswer(s.Connector().Observe(ctx, ObserveQuery{Slot: s.Slot, OperationID: operation,
		Request: ConnectorObservation{WorkspaceID: workspace, RelativePath: path}}))
}

// Disclosure admits one read lease on the slot.
func (s SelfTestSlot) Disclosure(ctx context.Context) (capability.CurrentMutationObservation, error) {
	out, err := s.Connector().Observation(ctx, ObservationQuery{Slot: s.Slot})
	if err != nil {
		return nil, err
	}
	return out.Observation, nil
}

// fileAnswer is one connector result as the self-test reads it. An absent
// result without an error stays absent, while a result without a response is an
// unknown outcome, as at the contract's boundary.
func fileAnswer(out interface {
	Answer() (*ConnectorResult, bool)
}, err error) (*client.SelfTestOutcome, error) {
	if err != nil {
		return nil, err
	}
	r, present := out.Answer()
	if !present {
		return nil, nil
	}
	if r == nil {
		return nil, &Boundary{}
	}
	outcome := &client.SelfTestOutcome{OperationID: r.OperationID, Phase: r.Phase, Publication: r.Publication, RelativePath: r.RelativePath, Receipt: r.Receipt != nil, FailureCode: failureCode(r.Failure)}
	if r.Receipt != nil {
		outcome.ReceiptKind, outcome.AfterSHA256 = r.Receipt.Operation, r.Receipt.AfterSHA256
	}
	return outcome, nil
}
