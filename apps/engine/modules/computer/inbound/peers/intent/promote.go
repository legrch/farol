package intent

import (
	"context"

	intentsvc "github.com/legrch/farol/apps/engine/modules/computer/app/services/intent"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/intent"
)

// PromoteRequest is the owner's explicit Send of a preview.
type PromoteRequest struct {
	OperationID string
	Receipt     Receipt
	Capture     Capture
	Prompt      string
}

// Binding is the Chat identity of a promoted turn.
type Binding struct {
	ProfileID         string
	BackendGeneration string
	OwnerID           string
	SessionID         string
	TaskID            string
	TaskEpoch         uint64
	ParticipantID     string
	TurnID            string
	OperationID       string
	TurnGeneration    uint64
}

// PromoteResponse names the turn Chat retained. It is queued and not sent.
type PromoteResponse struct {
	HandleID string
	Binding  Binding
}

// Promote turns the preview into its turn, once.
func (c *Server) Promote(ctx context.Context, request PromoteRequest) (*PromoteResponse, error) {
	if c == nil || c.owner == nil {
		return nil, errAbsent
	}
	in := captured(request.Capture)
	out, err := c.owner.PromoteIntent(ctx, intentsvc.PromoteIntentCommand{
		OperationID: request.OperationID,
		Receipt:     intent.Receipt(request.Receipt),
		Promotion: intent.Promotion{
			Selection:  in.Selection,
			Resolution: in.Resolution,
			Required:   in.Required,
			Prompt:     request.Prompt,
		},
	})
	if err != nil {
		return nil, classified(err)
	}
	return &PromoteResponse{
		HandleID: out.Handle.ID,
		Binding:  Binding(out.Handle.Binding),
	}, nil
}
