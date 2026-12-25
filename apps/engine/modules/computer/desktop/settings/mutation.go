package settings

import (
	"context"
	"encoding/json"
	"strconv"
	"sync"

	"github.com/legrch/farol/apps/engine/modules/computer/app/port"
	"github.com/legrch/farol/apps/engine/modules/computer/app/ports/capability"
	"github.com/legrch/farol/apps/engine/modules/computer/app/ports/client"
	"github.com/legrch/farol/apps/engine/modules/computer/app/ports/repo"
	"github.com/legrch/farol/apps/engine/modules/computer/app/ports/store"
	"github.com/legrch/farol/apps/engine/modules/computer/app/services/delivery"
	editsvc "github.com/legrch/farol/apps/engine/modules/computer/app/services/edit"
	mutationsvc "github.com/legrch/farol/apps/engine/modules/computer/app/services/mutation"
	operationsvc "github.com/legrch/farol/apps/engine/modules/computer/app/services/operation"
	selftestsvc "github.com/legrch/farol/apps/engine/modules/computer/app/services/selftest"
	mutationct "github.com/legrch/farol/apps/engine/modules/computer/contracts/mutation"
	workspacect "github.com/legrch/farol/apps/engine/modules/computer/contracts/workspace"
	connector "github.com/legrch/farol/apps/engine/modules/computer/domain/connector"
	state "github.com/legrch/farol/apps/engine/modules/computer/domain/mutation"
	wire "github.com/legrch/farol/gen/desktop/v1"
	"github.com/legrch/farol/pkg/envelope"
)

// Mutation is the Settings mutation owner's one edit and its observation over
// one root's ledger, approval and journal/native owner. Production reaches it
// only through Delivery, which saves the pending publication first. The zero
// value refuses.
type Mutation struct {
	Ledger                         repo.SettingsLedger
	OwnerID, ProfileID, ComputerID string
	// Renew refreshes the current approval; Authority resolves the settings
	// authority of a publication.
	Renew      func(context.Context) error
	Authority  func(context.Context, wire.ComputerAuthorityPublication) (capability.CurrentOwnerApproval, error)
	Repository repo.MutationRepository
	Native     store.MutableWorkspace
	Digester   client.MutationDigester
	// Clock is the root's; Fallback serves a root without one.
	Clock, Fallback port.Clock
}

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

func invalidMutation() error {
	return &mutationct.Failure{Code: "COMPUTER_INVALID_REQUEST", Source: "contract", Retry: "never"}
}

func (m Mutation) service() *editsvc.Service {
	return editsvc.New(editsvc.Dependencies{Ledger: m.Ledger, Renew: m.Renew, Observer: m.reader, Invalid: invalidMutation,
		InProgress: func() error {
			return &mutationct.Failure{Code: "COMPUTER_MUTATION_IN_PROGRESS", Source: "operation-store", Retry: "never"}
		}})
}

func (m Mutation) selection(operation string, generation uint64) mutationsvc.OwnerSelection {
	return mutationsvc.OwnerSelection{OperationID: operation, OwnerID: m.OwnerID, ProfileID: m.ProfileID, ComputerID: m.ComputerID, ComputerGeneration: generation}
}

// reader observes an edit of an earlier lifetime from the journal alone.
func (m Mutation) reader(operation string, generation uint64) (repo.SettingsObserver, error) {
	reader, err := mutationsvc.NewOwnerObserver(m.selection(operation, generation), m.Repository)
	if err != nil {
		return nil, err
	}
	return retained{contract: mutationct.NewOwnerObservation(reader)}, nil
}

// Edit makes the one attempt of operation.
func (m Mutation) Edit(ctx context.Context, operation string, in wire.ComputerSettingsEditRequest) (*wire.ComputerSettingsMutationResponse, error) {
	if m.Ledger == nil || ctx == nil || ctx.Err() != nil || !envelope.ValidID(operation) || envelope.ValidateValue("ComputerSettingsEditRequest", in) != nil || len(in.Edits) < 1 || len(in.Edits) > 256 {
		return nil, invalidMutation()
	}
	out, err := m.service().Edit(ctx, editsvc.EditCommand{OperationID: operation, Workspace: in.WorkspaceId, Path: in.RelativePath,
		Request: &editRequest{owner: m, operation: operation, in: in}})
	if err != nil {
		return nil, err
	}
	response, _ := out.Response.(*wire.ComputerSettingsMutationResponse)
	return response, nil
}

// Observe reads the outcome of the exact original edit.
func (m Mutation) Observe(ctx context.Context, in wire.ComputerSettingsMutationRead) (*wire.ComputerSettingsMutationResponse, error) {
	if m.Ledger == nil || ctx == nil || ctx.Err() != nil || envelope.ValidateValue("ComputerSettingsMutationRead", in) != nil {
		return nil, invalidMutation()
	}
	generation, err := computerGeneration(in.ComputerGeneration)
	if err != nil {
		return nil, err
	}
	out, err := m.service().Observe(ctx, editsvc.ObserveQuery{OperationID: in.OperationId, Workspace: in.WorkspaceId, Path: in.RelativePath, Generation: generation})
	if err != nil {
		return nil, err
	}
	response, _ := out.Response.(*wire.ComputerSettingsMutationResponse)
	return response, nil
}

// computerGeneration reads a generation the wire can carry exactly.
func computerGeneration(value string) (uint64, error) {
	generation, err := strconv.ParseUint(value, 10, 64)
	if err != nil || generation > state.MaxSafeInteger {
		return 0, invalidMutation()
	}
	return generation, nil
}

// editRequest is one decoded edit as the service judges it.
type editRequest struct {
	owner     Mutation
	operation string
	in        wire.ComputerSettingsEditRequest
	request   mutationct.OwnerRequest
}

// Bound implements capability.SettingsRequest.
func (r *editRequest) Bound() (uint64, error) {
	raw, err := json.Marshal(r.in)
	if err != nil || len(raw) > 512*1024 {
		return 0, invalidMutation()
	}
	return computerGeneration(r.in.Publication.Generation)
}

// Validate implements capability.SettingsRequest.
func (r *editRequest) Validate() error {
	edits := make([]mutationct.TextEdit, len(r.in.Edits))
	for i, e := range r.in.Edits {
		edits[i] = mutationct.TextEdit{OldText: e.OldText, NewText: e.NewText}
	}
	r.request = mutationct.OwnerRequest{WorkspaceID: r.in.WorkspaceId, Operation: mutationct.Edit{RelativePath: r.in.RelativePath, ExpectedSHA256: r.in.ExpectedSHA256, Edits: edits}}
	return mutationct.ValidateOwnerRequest(r.request)
}

// Open implements capability.SettingsRequest.
func (r *editRequest) Open(ctx context.Context, generation uint64) (capability.SettingsExecution, error) {
	current, err := r.owner.Authority(ctx, r.in.Publication)
	if err != nil {
		return nil, err
	}
	clock := r.owner.Clock
	if clock == nil {
		clock = r.owner.Fallback
	}
	service, err := mutationsvc.NewForOwnerExecution(ctx, r.owner.selection(r.operation, generation), current, r.owner.Repository, r.owner.Native, r.owner.Digester, &sync.Mutex{}, clock)
	if err != nil {
		return nil, err
	}
	return execution{retained: retained{contract: mutationct.NewOwnerExecution(service)}, request: r.request, operation: r.operation, generation: generation}, nil
}

// execution is the selected owner engine of one edit.
type execution struct {
	retained
	request    mutationct.OwnerRequest
	operation  string
	generation uint64
}

// Observer implements capability.SettingsExecution.
func (e execution) Observer() repo.SettingsObserver { return e.retained }

// Execute implements capability.SettingsExecution.
func (e execution) Execute(ctx context.Context) (*repo.SettingsAnswer, error) {
	out, err := e.contract.Execute(ctx, e.request)
	if err != nil {
		return nil, err
	}
	edit, _ := e.request.Operation.(mutationct.Edit)
	return answer(MutationResult(e.operation, e.request.WorkspaceID, edit.RelativePath, e.generation, out))
}

// EditToWire is the mutation owner's edit for one dispatched delivery request.
func EditToWire(request delivery.EditInput) wire.ComputerSettingsEditRequest {
	edits := make([]wire.ComputerTextEdit, len(request.Operation.Edits))
	for i, edit := range request.Operation.Edits {
		edits[i] = wire.ComputerTextEdit{OldText: edit.OldText, NewText: edit.NewText}
	}
	return wire.ComputerSettingsEditRequest{Publication: publicationToWire(request.Authority), WorkspaceId: request.WorkspaceID, RelativePath: request.Operation.RelativePath, ExpectedSHA256: request.Operation.ExpectedSHA256, Edits: edits}
}

// ReadToWire is the mutation owner's read of one retained delivery identity.
func ReadToWire(selected delivery.Selection, request delivery.Observation) wire.ComputerSettingsMutationRead {
	return wire.ComputerSettingsMutationRead{OperationId: selected.OperationID, WorkspaceId: request.WorkspaceID, RelativePath: request.RelativePath, ComputerGeneration: envelope.Decimal(selected.ComputerGeneration)}
}

func publicationFromWire(p wire.ComputerAuthorityPublication) connector.Publication {
	return connector.Publication{Fence: p.Fence, StoreRevision: p.StoreRevision, SettingsRevision: p.SettingsRevision, Generation: p.Generation, ApprovalDigest: p.ApprovalDigest, PublishOperationID: p.PublishOperationId}
}

func publicationToWire(p connector.Publication) wire.ComputerAuthorityPublication {
	return wire.ComputerAuthorityPublication{Fence: p.Fence, StoreRevision: p.StoreRevision, SettingsRevision: p.SettingsRevision, Generation: p.Generation, ApprovalDigest: p.ApprovalDigest, PublishOperationId: p.PublishOperationID}
}

// retained reads one original edit's outcome through its owner contract, the
// executed one or a read-only one. The record keeps it.
type retained struct{ contract *mutationct.OwnerContract }

// Observe implements repo.SettingsObserver.
func (r retained) Observe(ctx context.Context, q repo.SettingsObservation) (*repo.SettingsAnswer, error) {
	out, err := r.contract.Observe(ctx, mutationct.OwnerObservation{WorkspaceID: q.Workspace, RelativePath: q.Path})
	if err != nil {
		return nil, err
	}
	return answer(MutationResult(q.OperationID, q.Workspace, q.Path, q.Generation, out))
}

// answer is the disclosed response and the facts that settle it.
func answer(result *wire.ComputerSettingsMutationResponse, err error) (*repo.SettingsAnswer, error) {
	if err != nil {
		return nil, err
	}
	return &repo.SettingsAnswer{Phase: result.Phase, Publication: result.Publication, Response: result}, nil
}
