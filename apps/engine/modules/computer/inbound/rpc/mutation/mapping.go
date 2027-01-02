package mutation

import (
	"encoding/json"
	"errors"
	"strings"

	"google.golang.org/protobuf/encoding/protojson"

	capabilityport "github.com/legrch/farol/apps/engine/modules/computer/app/ports/capability"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/identity"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/mutation"
	computerv1 "github.com/legrch/farol/gen/computer/v1"
	wire "github.com/legrch/farol/gen/desktop/v1"
	"github.com/legrch/farol/pkg/envelope"
)

var errResultCrossed = errors.New("connector_mutation_result_crossed")

func execution(in *computerv1.ConnectorExecution) identity.Execution {
	return identity.Execution{
		OwnerID:       in.GetOwnerId(),
		SessionID:     in.GetSessionId(),
		TaskID:        in.GetTaskId(),
		TaskEpoch:     in.GetTaskEpoch(),
		ParticipantID: in.GetParticipantId(),
		TurnID:        in.GetTurnId(),
		Generation:    in.GetGeneration(),
	}
}

func executionMessage(held identity.Execution) *computerv1.ConnectorExecution {
	return &computerv1.ConnectorExecution{
		OwnerId:       held.OwnerID,
		SessionId:     held.SessionID,
		TaskId:        held.TaskID,
		TaskEpoch:     held.TaskEpoch,
		ParticipantId: held.ParticipantID,
		TurnId:        held.TurnID,
		Generation:    held.Generation,
	}
}

// text is a string of the ledger as a message holds it.
func text(held string) string {
	return strings.ToValidUTF8(held, "\uFFFD")
}

// target is the operation's relative path and kind.
func target(op mutation.Operation) (string, mutation.Kind) {
	switch v := op.(type) {
	case mutation.Write:
		return v.RelativePath, mutation.WriteKind
	case mutation.Edit:
		return v.RelativePath, mutation.EditKind
	case mutation.Remove:
		return v.RelativePath, mutation.RemoveKind
	default:
		return "", ""
	}
}

// MutationResult is one mutation result's answer under the slot's current
// execution. Original correlation remains separate from the current request: in
// particular, reconnect may read an older result but cannot rewrite its
// host/call provenance. A result crossed with its request is an error. A nil
// input is a read.
func MutationResult(slot capabilityport.Slot, call, operation, workspace, path string, input mutation.Operation, out *mutation.ConnectorOutcome) (*computerv1.ConnectorMutationResponse, error) {
	invalid := func() (*computerv1.ConnectorMutationResponse, error) {
		return nil, errResultCrossed
	}
	if slot == nil || out == nil || out.OperationID != operation || out.WorkspaceID != workspace || out.RelativePath != path || out.ComputerGeneration > mutation.MaxSafeInteger {
		return invalid()
	}
	o := out.Origin
	if o.ConnectorGeneration == 0 || o.TaskEpoch == 0 || o.TaskEpoch > mutation.MaxSafeInteger || o.Generation == 0 || o.Generation > mutation.MaxSafeInteger {
		return invalid()
	}
	current := slot.Execution()
	binding := identity.Binding{
		BuildID:             o.BuildID,
		ProfileID:           slot.Binding().ProfileID,
		BackendGeneration:   o.BackendGeneration,
		RuntimeID:           o.RuntimeID,
		ConnectorGeneration: envelope.Decimal(o.ConnectorGeneration),
	}
	original := identity.Execution{
		OwnerID:       current.OwnerID,
		SessionID:     o.SessionID,
		TaskID:        o.TaskID,
		TaskEpoch:     envelope.Decimal(o.TaskEpoch),
		ParticipantID: o.ParticipantID,
		TurnID:        o.TurnID,
		Generation:    envelope.Decimal(o.Generation),
	}
	var before *string
	if input != nil {
		_, kind := target(input)
		if binding != slot.Binding() || original != current || o.CallID != call || o.Operation != kind || envelope.Decimal(out.ComputerGeneration) != slot.Publication().Generation {
			return invalid()
		}
		switch v := input.(type) {
		case mutation.Write:
			before = v.ExpectedSHA256
		case mutation.Edit:
			before = &v.ExpectedSHA256
		case mutation.Remove:
			before = &v.ExpectedSHA256
		default:
			return invalid()
		}
	}
	origin := &computerv1.ConnectorMutationOrigin{
		Binding: &computerv1.ConnectorBinding{
			BuildId:             text(binding.BuildID),
			ProfileId:           text(binding.ProfileID),
			BackendGeneration:   text(binding.BackendGeneration),
			RuntimeId:           text(binding.RuntimeID),
			ConnectorGeneration: binding.ConnectorGeneration,
		},
		Execution: executionMessage(identity.Execution{
			OwnerID:       text(original.OwnerID),
			SessionID:     text(original.SessionID),
			TaskID:        text(original.TaskID),
			TaskEpoch:     original.TaskEpoch,
			ParticipantID: text(original.ParticipantID),
			TurnID:        text(original.TurnID),
			Generation:    original.Generation,
		}),
		CallId:    text(o.CallID),
		Operation: text(string(o.Operation)),
	}
	result := &computerv1.ConnectorMutationResponse{
		Execution:          executionMessage(current),
		CallId:             call,
		OperationId:        operation,
		WorkspaceId:        workspace,
		RelativePath:       path,
		ComputerGeneration: out.ComputerGeneration,
		Origin:             origin,
		Phase:              text(out.Phase),
		Publication:        text(out.Publication),
	}
	switch out.Phase {
	case "completed":
		v := out.Receipt
		if v == nil || out.Failure != nil || v.Operation != o.Operation || v.RelativePath != path || v.Bytes > 8*1024*1024 || v.Replacements > 256 ||
			(v.Operation == "write" && v.Replacements != 0) || (v.Operation == "edit" && (v.Replacements == 0 || v.BeforeSHA256 == nil)) {
			return invalid()
		}
		if input != nil && ((before == nil) != (v.BeforeSHA256 == nil) || before != nil && *before != *v.BeforeSHA256) {
			return invalid()
		}
		if v.Operation == "remove" {
			if v.BeforeSHA256 == nil || v.Bytes != 0 || v.Replacements != 0 || v.AfterSHA256 != "" {
				return invalid()
			}
			result.RemoveReceipt = &computerv1.RemoveReceipt{
				Operation:    "remove",
				RelativePath: v.RelativePath,
				BeforeSha256: text(*v.BeforeSHA256),
			}
		} else {
			result.Receipt = &computerv1.MutationReceipt{
				Operation:    text(string(v.Operation)),
				RelativePath: v.RelativePath,
				Bytes:        v.Bytes,
				Replacements: v.Replacements,
				AfterSha256:  text(v.AfterSHA256),
			}
			if v.BeforeSHA256 != nil {
				hash := text(*v.BeforeSHA256)
				result.Receipt.BeforeSha256 = &hash
			}
		}
	case "failed", "outcome_unknown":
		v := out.Failure
		if v == nil || out.Receipt != nil || (out.Phase == "outcome_unknown") != (v.Code == "WORKSPACE_MUTATION_OUTCOME_UNKNOWN") {
			return invalid()
		}
		result.Failure = &computerv1.MutationFailure{
			Code:   text(v.Code),
			Source: text(v.Source),
			Retry:  "never",
		}
	default:
		return invalid()
	}
	// The answer is measured and admitted as it will be spelled.
	data, err := protojson.MarshalOptions{EmitDefaultValues: true}.Marshal(result)
	if err == nil {
		data, err = json.Marshal(json.RawMessage(data))
	}
	if err != nil || len(data) > 64*1024 || wire.Validate("ComputerConnectorMutationResponse", data) != nil {
		return invalid()
	}
	return result, nil
}
