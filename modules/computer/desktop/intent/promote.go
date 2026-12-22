package intent

import (
	"context"

	wire "github.com/legrch/farol/gen/desktop/v1"
	"github.com/legrch/farol/modules/computer/app/ports/peer"
	intentsvc "github.com/legrch/farol/modules/computer/app/services/intent"
	"github.com/legrch/farol/transport/desktop"
)

func (a *Adapter) promotion() desktop.Method {
	// Concurrent: promotion may wait for Chat's writer, which a browser reply on
	// this same pipe releases. The owner's effects gate still serializes it.
	return desktop.Method{Concurrent: true, Handle: func(ctx context.Context, r desktop.Request) (*desktop.Outcome, error) {
		var in wire.ChatReadIntentPromote
		if r.OperationID == "" || desktop.DecodeBody(r, "ChatReadIntentPromote", &in) != nil {
			return desktop.InvalidRequest()
		}
		v, err := a.Promote(ctx, r.OperationID, in)
		return Outcome("ChatHandle", v, err)
	}}
}

// Promote is the explicit Send of a preview.
func (a *Adapter) Promote(ctx context.Context, operation string, in wire.ChatReadIntentPromote) (*wire.ChatHandle, error) {
	if a.owner == nil {
		return nil, unavailable()
	}
	r := in.Resolution
	out, err := a.owner.Promote(ctx, intentsvc.PromoteCommand{
		OperationID: operation, Invalid: invalid(operation, "ChatReadIntentPromote", in), Receipt: receipt(in.Admission),
		Promotion: peer.IntentPromotion{Prompt: in.Prompt, Selection: portSelection(in.Selection),
			Resolution: peer.IntentResolution{RequestedAlias: r.RequestedAlias, RequestedExecutor: r.RequestedExecutor, RequestedEffort: r.RequestedEffort, RequestedMode: r.RequestedMode, Resolved: portSelection(r.Resolved), ConfigSHA256: r.ConfigSHA256, TranslationID: r.TranslationId},
			Required:   peer.IntentControls{Model: in.Required.Model, Effort: in.Required.Effort, Mode: in.Required.Mode, Connector: in.Required.Connector}},
	})
	if err != nil {
		return nil, err
	}
	b := out.Handle.Binding
	return &wire.ChatHandle{HandleId: out.Handle.ID, Binding: wire.ChatTurnBinding{ProfileId: b.ProfileID, BackendGeneration: b.BackendGeneration, OwnerId: b.OwnerID, SessionId: b.SessionID, TaskId: b.TaskID, TaskEpoch: desktop.Decimal(b.TaskEpoch), ParticipantId: b.ParticipantID, TurnId: b.TurnID, OperationId: b.OperationID, TurnGeneration: desktop.Decimal(b.TurnGeneration)}}, nil
}
