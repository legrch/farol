package turn

import (
	"context"

	turnsvc "github.com/legrch/farol/apps/engine/modules/chat/app/services/turn"
	wire "github.com/legrch/farol/gen/desktop/v1"
	"github.com/legrch/farol/pkg/envelope"
)

func (s *Ingress) serveResultAck(ctx context.Context, r envelope.Request) (*envelope.Outcome, error) {
	var in wire.ChatResultAck
	if r.OperationID == "" || envelope.DecodeBody(r, "ChatResultAck", &in) != nil {
		return envelope.InvalidRequest()
	}
	_, err := s.turns.Acknowledge(ctx, turnsvc.AcknowledgeCommand{Handle: in.HandleId, ResultID: in.ResultId})
	return outcome("Empty", wire.Empty{}, err)
}

func (s *Ingress) serveFrameAck(ctx context.Context, r envelope.Request) (*envelope.Outcome, error) {
	var in wire.ChatFrameAck
	if r.OperationID == "" || envelope.DecodeBody(r, "ChatFrameAck", &in) != nil {
		return envelope.InvalidRequest()
	}
	out, err := s.turns.AcknowledgeFrame(ctx, turnsvc.AcknowledgeFrameCommand{Handle: in.HandleId, Sequence: envelope.Uint(in.Sequence)})
	if err != nil {
		return outcome("ChatFrameAckResult", nil, err)
	}
	return envelope.ShapedResult("ChatFrameAckResult", wire.ChatFrameAckResult{Status: string(out.Status)}, nil)
}
