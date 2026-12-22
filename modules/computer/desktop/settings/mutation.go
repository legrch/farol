package settings

import (
	"context"
	"encoding/json"

	wire "github.com/legrch/farol/gen/desktop/v1"
	delivery "github.com/legrch/farol/modules/computer/app/services/settingsdelivery"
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
