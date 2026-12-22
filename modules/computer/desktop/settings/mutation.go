package settings

import (
	"context"
	"encoding/json"

	wire "github.com/legrch/farol/gen/desktop/v1"
	"github.com/legrch/farol/modules/computer/app/port"
	delivery "github.com/legrch/farol/modules/computer/app/services/settingsdelivery"
	mutationct "github.com/legrch/farol/modules/computer/contracts/mutation"
	connector "github.com/legrch/farol/modules/computer/domain/connector"
	"github.com/legrch/farol/pkg/ipc"
	"github.com/legrch/farol/transport/desktop"
)

// Mutation is the desktop routes of the Settings mutation owner: its one edit
// and its read-only observation. Production serves neither: it edits through
// Delivery, which saves the pending publication first.
type Mutation struct {
	Edit func(context.Context, string, wire.ComputerSettingsEditRequest) (*wire.ComputerSettingsMutationResponse, error)
	Read func(context.Context, wire.ComputerSettingsMutationRead) (*wire.ComputerSettingsMutationResponse, error)
}

// Methods is the edit and mutation read methods.
func (m Mutation) Methods() map[string]desktop.Method {
	return map[string]desktop.Method{
		"computer.settings.edit": {Concurrent: true, Handle: func(ctx context.Context, r desktop.Request) (*desktop.Outcome, error) {
			if r.OperationID == "" || len(r.Body) > 512*1024 || ipc.ValidateJSON(r.Body) != nil || wire.Validate("ComputerSettingsEditRequest", r.Body) != nil {
				return desktop.InvalidRequest()
			}
			var in wire.ComputerSettingsEditRequest
			if json.Unmarshal(r.Body, &in) != nil {
				return desktop.InvalidRequest()
			}
			out, err := m.Edit(ctx, r.OperationID, in)
			return mutationOutcome(out, err)
		}},
		"computer.settings.mutation.read": {Concurrent: true, Handle: func(ctx context.Context, r desktop.Request) (*desktop.Outcome, error) {
			if r.OperationID != "" || ipc.ValidateJSON(r.Body) != nil || wire.Validate("ComputerSettingsMutationRead", r.Body) != nil {
				return desktop.InvalidRequest()
			}
			var in wire.ComputerSettingsMutationRead
			if json.Unmarshal(r.Body, &in) != nil {
				return desktop.InvalidRequest()
			}
			out, err := m.Read(ctx, in)
			return mutationOutcome(out, err)
		}},
	}
}

// EditToWire is the mutation owner's edit for one dispatched delivery request.
func EditToWire(request delivery.EditRequest) wire.ComputerSettingsEditRequest {
	edits := make([]wire.ComputerTextEdit, len(request.Operation.Edits))
	for i, edit := range request.Operation.Edits {
		edits[i] = wire.ComputerTextEdit{OldText: edit.OldText, NewText: edit.NewText}
	}
	return wire.ComputerSettingsEditRequest{Publication: publicationToWire(request.Authority), WorkspaceId: request.WorkspaceID, RelativePath: request.Operation.RelativePath, ExpectedSHA256: request.Operation.ExpectedSHA256, Edits: edits}
}

// ReadToWire is the mutation owner's read of one retained delivery identity.
func ReadToWire(selected delivery.Selection, request delivery.Observation) wire.ComputerSettingsMutationRead {
	return wire.ComputerSettingsMutationRead{OperationId: selected.OperationID, WorkspaceId: request.WorkspaceID, RelativePath: request.RelativePath, ComputerGeneration: desktop.Decimal(selected.ComputerGeneration)}
}

func publicationFromWire(p wire.ComputerAuthorityPublication) connector.Publication {
	return connector.Publication{Fence: p.Fence, StoreRevision: p.StoreRevision, SettingsRevision: p.SettingsRevision, Generation: p.Generation, ApprovalDigest: p.ApprovalDigest, PublishOperationID: p.PublishOperationId}
}

func publicationToWire(p connector.Publication) wire.ComputerAuthorityPublication {
	return wire.ComputerAuthorityPublication{Fence: p.Fence, StoreRevision: p.StoreRevision, SettingsRevision: p.SettingsRevision, Generation: p.Generation, ApprovalDigest: p.ApprovalDigest, PublishOperationId: p.PublishOperationID}
}

// retained reads one original edit's outcome through its owner contract.
type retained struct{ contract *mutationct.OwnerContract }

// Retain is the observer of one edit over its owner contract, the executed
// one or a read-only one. The record keeps it.
func Retain(contract *mutationct.OwnerContract) port.SettingsObserver {
	return retained{contract: contract}
}

// Observe implements port.SettingsObserver.
func (r retained) Observe(ctx context.Context, q port.SettingsObservation) (*port.SettingsAnswer, error) {
	out, err := r.contract.Observe(ctx, mutationct.OwnerObservation{WorkspaceID: q.Workspace, RelativePath: q.Path})
	if err != nil {
		return nil, err
	}
	return answer(MutationResult(q.OperationID, q.Workspace, q.Path, q.Generation, out))
}

// answer is the disclosed response and the facts that settle it.
func answer(result *wire.ComputerSettingsMutationResponse, err error) (*port.SettingsAnswer, error) {
	if err != nil {
		return nil, err
	}
	return &port.SettingsAnswer{Phase: result.Phase, Publication: result.Publication, Response: result}, nil
}
