package read

import (
	"context"
	"crypto/sha256"

	"google.golang.org/protobuf/encoding/protojson"
	"google.golang.org/protobuf/proto"

	readsvc "github.com/legrch/farol/apps/engine/modules/chat/app/services/read"
	"github.com/legrch/farol/apps/engine/modules/chat/domain"
	"github.com/legrch/farol/apps/engine/modules/chat/domain/read"
	"github.com/legrch/farol/apps/engine/modules/chat/domain/selection"
	chatv1 "github.com/legrch/farol/gen/chat/v1"
	wire "github.com/legrch/farol/gen/desktop/v1"
	"github.com/legrch/farol/pkg/invocation"
)

var submitting = invocation.Call[wire.ChatReadonlySubmit, *chatv1.ReadSubmitted]{
	Response: "ChatReadonlySubmitted",
}

// Submit is the one call that sends the message.
func (s *Server) Submit(ctx context.Context, in *chatv1.ReadSubmit) (*chatv1.ReadSubmitted, error) {
	operation, err := named(ctx)
	if err != nil {
		return nil, err
	}
	var cmd readsvc.SubmitPreviewCommand
	if err := s.mapping.Configure(in, &cmd); err != nil {
		return nil, domain.ErrConversationRefused
	}
	// The digest is that of the model question alone. The lists keep their order
	// in it.
	raw, err := proto.MarshalOptions{Deterministic: true}.Marshal(&chatv1.ReadSubmit{
		Policy:    in.GetPolicy(),
		Requested: in.GetRequested(),
		Profiles:  in.GetProfiles(),
	})
	if err != nil {
		return nil, err
	}
	asked := in.GetRequested()
	cmd.OperationID, cmd.ID = operation, in.GetOperationId()
	s.mapping.Submit(in.GetFacts(), &cmd)
	cmd.Saved, cmd.Confirmed = in.GetSaved(), in.GetConfirmed()
	cmd.Digest = sha256.Sum256(raw)
	cmd.Request = selection.ModelRequest{
		Harness:       asked.Harness,
		Model:         asked.Model,
		Effort:        asked.Effort,
		RequestedMode: asked.Mode,
	}
	out, err := s.reads.For(s.answerable).SubmitPreview(ctx, cmd)
	if err != nil {
		return nil, err
	}
	answer := &chatv1.ReadSubmitted{Dropped: out.Dropped}
	if out.Started == nil {
		answer.Code = &out.Code
		return answer, nil
	}
	answer.Started = s.mapping.Started(handle(out.Started.Turn), out.Started.Capture)
	return answer, nil
}

// answerable judges a selection before there is a turn: the start that would
// be answered for it, spelled as an answer is, fits the wire.
func (s *Server) answerable(capture selection.Capture) bool {
	// A handle of the wire's shape stands for the turn.
	sample := &chatv1.TurnHandle{
		HandleId: "h",
		Binding: &chatv1.TurnBinding{
			ProfileId:         "p",
			BackendGeneration: "b",
			OwnerId:           "o",
			SessionId:         "s",
			TaskId:            "t",
			TaskEpoch:         1,
			ParticipantId:     "a",
			TurnId:            "u",
			OperationId:       "i",
			TurnGeneration:    1,
		},
	}
	data, err := protojson.MarshalOptions{EmitDefaultValues: true}.Marshal(s.mapping.Started(sample, capture))
	return err == nil && wire.Validate("ChatStarted", data) == nil
}

// handle is the queued turn in the contract.
func handle(turn read.Turn) *chatv1.TurnHandle {
	b := turn.Binding
	return &chatv1.TurnHandle{
		HandleId: turn.HandleID,
		Binding: &chatv1.TurnBinding{
			ProfileId:         b.ProfileID,
			BackendGeneration: b.BackendGeneration,
			OwnerId:           b.OwnerID,
			SessionId:         b.SessionID,
			TaskId:            b.TaskID,
			TaskEpoch:         b.TaskEpoch,
			ParticipantId:     b.ParticipantID,
			TurnId:            b.TurnID,
			OperationId:       b.OperationID,
			TurnGeneration:    b.TurnGeneration,
		},
	}
}
