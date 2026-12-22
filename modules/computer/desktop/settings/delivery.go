package settings

import (
	"context"
	"encoding/json"

	wire "github.com/legrch/farol/gen/desktop/v1"
	delivery "github.com/legrch/farol/modules/computer/app/services/settingsdelivery"
	"github.com/legrch/farol/pkg/ipc"
	"github.com/legrch/farol/transport/desktop"
)

// Outcomes reaches the mutation owner's edit and retained reader for pending
// edit delivery, in the delivery owner's values.
type Outcomes struct {
	Edit func(context.Context, string, wire.ComputerSettingsEditRequest) (*wire.ComputerSettingsMutationResponse, error)
	Read func(context.Context, wire.ComputerSettingsMutationRead) (*wire.ComputerSettingsMutationResponse, error)
}

var _ delivery.Outcomes = Outcomes{}

// Execute dispatches the one edit of a saved pending publication.
func (o Outcomes) Execute(ctx context.Context, selected delivery.Selection, request delivery.EditRequest) (*delivery.Response, error) {
	return ResponseFromWire(o.Edit(ctx, selected.OperationID, EditToWire(request)))
}

// Observe reads the outcome of the retained original edit.
func (o Outcomes) Observe(ctx context.Context, selected delivery.Selection, request delivery.Observation) (*delivery.Response, error) {
	return ResponseFromWire(o.Read(ctx, ReadToWire(selected, request)))
}

// Delivery is the desktop route of pending Settings edit delivery.
type Delivery struct{ Owner *delivery.Delivery }

// Apply maps one original edit to the delivery owner.
func (a Delivery) Apply(ctx context.Context, operation string, in wire.SettingsDeliveryApply) (*wire.SettingsDeliveryResult, error) {
	request := in.Request
	edits := make([]delivery.TextEdit, len(request.Edits))
	for i, edit := range request.Edits {
		edits[i] = delivery.TextEdit{OldText: edit.OldText, NewText: edit.NewText}
	}
	out, err := a.Owner.Apply(ctx, delivery.ApplyCommand{OperationID: operation, Publication: publicationFromWire(request.Publication), WorkspaceID: request.WorkspaceId,
		Operation: delivery.Edit{RelativePath: request.RelativePath, ExpectedSHA256: request.ExpectedSHA256, Edits: edits}})
	if err != nil {
		return nil, err
	}
	return offerToWire(out.Offer)
}

// Observe asks for the outcome of the exact retained pending.
func (a Delivery) Observe(ctx context.Context, in wire.SettingsDeliveryObserve) (*wire.SettingsDeliveryResult, error) {
	// An unreadable pending names nothing. It still reaches the owner, whose
	// freeze and first load answer before the pending is judged.
	pending, _ := pendingFromWire(in.Pending)
	out, err := a.Owner.Observe(ctx, delivery.ObserveCommand{Pending: pending})
	if err != nil {
		return nil, err
	}
	return offerToWire(out.Offer)
}

// Acknowledge clears the pending whose offered receipt the caller names.
func (a Delivery) Acknowledge(ctx context.Context, in wire.SettingsDeliveryACK) (*wire.SettingsDeliveryACKResult, error) {
	pending, err := pendingFromWire(in.Pending)
	if err != nil {
		return nil, err
	}
	if _, err := a.Owner.Acknowledge(ctx, delivery.AcknowledgeCommand{ReceiptID: in.ReceiptId, Pending: pending}); err != nil {
		return nil, err
	}
	return &wire.SettingsDeliveryACKResult{ReceiptId: in.ReceiptId, Pending: in.Pending, Acknowledged: true}, nil
}

// Methods is the apply, observe and ACK routes. Observe includes offering an
// uncertainty result, so it is an effect method with its own transport ID; the
// original edit ID remains inside Pending and is never dispatched again.
func (a Delivery) Methods() map[string]desktop.Method {
	return map[string]desktop.Method{
		"computer.settings.delivery.apply": {Concurrent: true, Handle: func(ctx context.Context, r desktop.Request) (*desktop.Outcome, error) {
			var in wire.SettingsDeliveryApply
			if decodeDelivery("SettingsDeliveryApply", r, &in) != nil {
				return desktop.InvalidRequest()
			}
			call, cancel, err := callContext(ctx, in.DeadlineMillis)
			if err != nil {
				return desktop.InvalidRequest()
			}
			defer cancel()
			out, err := a.Apply(call, r.OperationID, in)
			return deliveryOutcome("SettingsDeliveryResult", out, err)
		}},
		"computer.settings.delivery.observe": {Concurrent: true, Handle: func(ctx context.Context, r desktop.Request) (*desktop.Outcome, error) {
			var in wire.SettingsDeliveryObserve
			if decodeDelivery("SettingsDeliveryObserve", r, &in) != nil {
				return desktop.InvalidRequest()
			}
			call, cancel, err := callContext(ctx, in.DeadlineMillis)
			if err != nil {
				return desktop.InvalidRequest()
			}
			defer cancel()
			out, err := a.Observe(call, in)
			return deliveryOutcome("SettingsDeliveryResult", out, err)
		}},
		"computer.settings.delivery.ack": {Concurrent: true, Handle: func(ctx context.Context, r desktop.Request) (*desktop.Outcome, error) {
			var in wire.SettingsDeliveryACK
			if decodeDelivery("SettingsDeliveryACK", r, &in) != nil {
				return desktop.InvalidRequest()
			}
			call, cancel, err := callContext(ctx, in.DeadlineMillis)
			if err != nil {
				return desktop.InvalidRequest()
			}
			defer cancel()
			out, err := a.Acknowledge(call, in)
			return deliveryOutcome("SettingsDeliveryACKResult", out, err)
		}},
	}
}

func decodeDelivery(shape string, r desktop.Request, value any) error {
	if !desktop.ValidID(r.OperationID) || len(r.Body) > 512*1024 || ipc.ValidateJSON(r.Body) != nil || wire.Validate(shape, r.Body) != nil {
		return delivery.ErrInvalid
	}
	return json.Unmarshal(r.Body, value)
}
