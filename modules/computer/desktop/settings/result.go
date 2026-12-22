package settings

import (
	"errors"
	"strconv"

	wire "github.com/legrch/farol/gen/desktop/v1"
	"github.com/legrch/farol/modules/computer/app/services/delivery"
	mutationct "github.com/legrch/farol/modules/computer/contracts/mutation"
	"github.com/legrch/farol/transport/desktop"
)

var errResultCrossed = errors.New("settings_mutation_result_crossed")

// MutationResult discloses the owner's answer only when it is the exact one
// asked for: the same operation, workspace, generation and path, and a receipt
// or failure that matches its phase.
func MutationResult(operation, workspace, path string, generation uint64, out *mutationct.OwnerResponse) (*wire.ComputerSettingsMutationResponse, error) {
	invalid := func() (*wire.ComputerSettingsMutationResponse, error) {
		return nil, errResultCrossed
	}
	if out == nil || out.OperationID != operation || out.WorkspaceID != workspace || out.ComputerGeneration != generation {
		return invalid()
	}
	result := &wire.ComputerSettingsMutationResponse{OperationId: operation, WorkspaceId: workspace, ComputerGeneration: desktop.Decimal(generation), Phase: out.Phase, Publication: out.Publication}
	switch out.Phase {
	case "completed":
		v := out.Receipt
		if v == nil || out.Failure != nil || v.Operation != "edit" || v.RelativePath != path || v.Bytes > 8*1024*1024 || v.Replacements < 1 || v.Replacements > 256 || v.BeforeSHA256 == nil {
			return invalid()
		}
		hash := *v.BeforeSHA256
		result.Receipt = &wire.ComputerMutationReceipt{Operation: v.Operation, RelativePath: v.RelativePath, Bytes: desktop.Decimal(v.Bytes), Replacements: v.Replacements, BeforeSHA256: &hash, AfterSHA256: v.AfterSHA256}
	case "failed", "outcome_unknown":
		v := out.Failure
		if v == nil || out.Receipt != nil || v.Retry != "never" || (out.Phase == "outcome_unknown") != (v.Code == "WORKSPACE_MUTATION_OUTCOME_UNKNOWN") {
			return invalid()
		}
		result.Failure = &wire.ComputerMutationFailure{Code: v.Code, Source: v.Source, Retry: v.Retry}
	default:
		return invalid()
	}
	if desktop.ValidateValue("ComputerSettingsMutationResponse", result) != nil {
		return invalid()
	}
	return result, nil
}

// ResponseFromWire maps a mutation owner's answer back to the delivery value.
func ResponseFromWire(v *wire.ComputerSettingsMutationResponse, err error) (*delivery.Outcome, error) {
	if err != nil {
		return nil, err
	}
	if v == nil {
		return nil, delivery.ErrInvalid
	}
	generation, err := strconv.ParseUint(v.ComputerGeneration, 10, 64)
	if err != nil {
		return nil, delivery.ErrInvalid
	}
	out := &delivery.Outcome{OperationID: v.OperationId, WorkspaceID: v.WorkspaceId, ComputerGeneration: generation, Phase: v.Phase, Publication: v.Publication}
	if v.Receipt != nil {
		r := v.Receipt
		bytes, err := strconv.ParseUint(r.Bytes, 10, 64)
		if err != nil {
			return nil, delivery.ErrInvalid
		}
		var before *string
		if r.BeforeSHA256 != nil {
			copy := *r.BeforeSHA256
			before = &copy
		}
		out.Receipt = &delivery.EffectReceipt{Operation: r.Operation, RelativePath: r.RelativePath, Bytes: bytes, Replacements: r.Replacements, BeforeSHA256: before, AfterSHA256: r.AfterSHA256}
	}
	if v.Failure != nil {
		out.Failure = &delivery.Failure{Code: v.Failure.Code, Source: v.Failure.Source}
	}
	return out, nil
}

// offerToWire names the retained pending alone while there is no outcome to show.
func offerToWire(offer delivery.Offer) (*wire.SettingsDeliveryResult, error) {
	pending := offer.Pending
	if offer.Outcome == nil {
		return &wire.SettingsDeliveryResult{State: "pending", Pending: *PendingToWire(&pending)}, nil
	}
	result, err := outcomeToWire(offer.Outcome, pending)
	if err != nil {
		return nil, err
	}
	retention := "memory_only"
	if offer.Retention == delivery.Durable {
		retention = "durable"
	}
	return &wire.SettingsDeliveryResult{State: "offered", Pending: *PendingToWire(&pending), ReceiptId: &offer.ReceiptID, Result: result, Retention: &retention}, nil
}

func outcomeToWire(v *delivery.Outcome, pending delivery.Pending) (*wire.ComputerSettingsMutationResponse, error) {
	if v == nil {
		return nil, delivery.ErrInvalid
	}
	out := &mutationct.OwnerResponse{OperationID: v.OperationID, WorkspaceID: v.WorkspaceID, ComputerGeneration: v.ComputerGeneration, Phase: v.Phase, Publication: v.Publication}
	if r := v.Receipt; r != nil {
		out.Receipt = &mutationct.Receipt{Operation: r.Operation, RelativePath: r.RelativePath, Bytes: r.Bytes, Replacements: r.Replacements, BeforeSHA256: r.BeforeSHA256, AfterSHA256: r.AfterSHA256}
	}
	if f := v.Failure; f != nil {
		out.Failure = &mutationct.OutcomeFailure{Code: f.Code, Source: f.Source, Retry: "never"}
	}
	return MutationResult(pending.OperationID, pending.WorkspaceID, pending.RelativePath, pending.ComputerGeneration, out)
}
