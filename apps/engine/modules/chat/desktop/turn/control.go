package turn

import (
	"context"

	wire "github.com/legrch/farol/gen/desktop/v1"
	"github.com/legrch/farol/pkg/envelope"
)

func (s *Ingress) serveCancel(ctx context.Context, r envelope.Request) (*envelope.Outcome, error) {
	var in wire.ChatHandleRequest
	if r.OperationID == "" || envelope.DecodeBody(r, "ChatHandleRequest", &in) != nil {
		return envelope.InvalidRequest()
	}
	h, e := s.Get(in.HandleId)
	if e != nil {
		return envelope.InvalidRequest()
	}
	return envelope.ShapedResult("Empty", wire.Empty{}, h.Conversation.Cancel(ctx))
}

func (s *Ingress) serveResume(ctx context.Context, r envelope.Request) (*envelope.Outcome, error) {
	var in wire.ChatHandleRequest
	if r.OperationID == "" || envelope.DecodeBody(r, "ChatHandleRequest", &in) != nil {
		return envelope.InvalidRequest()
	}
	h, e := s.Get(in.HandleId)
	if e != nil {
		return envelope.InvalidRequest()
	}
	return envelope.ShapedResult("Empty", wire.Empty{}, h.Conversation.Resume(ctx))
}

func (s *Ingress) serveResultAck(ctx context.Context, r envelope.Request) (*envelope.Outcome, error) {
	var in wire.ChatResultAck
	if r.OperationID == "" || envelope.DecodeBody(r, "ChatResultAck", &in) != nil {
		return envelope.InvalidRequest()
	}
	h, e := s.Get(in.HandleId)
	if e != nil {
		return envelope.InvalidRequest()
	}
	return envelope.ShapedResult("Empty", wire.Empty{}, h.Conversation.Acknowledge(ctx, in.ResultId))
}

func (s *Ingress) serveFrameAck(ctx context.Context, r envelope.Request) (*envelope.Outcome, error) {
	var in wire.ChatFrameAck
	if r.OperationID == "" || envelope.DecodeBody(r, "ChatFrameAck", &in) != nil {
		return envelope.InvalidRequest()
	}
	h, e := s.Get(in.HandleId)
	if e != nil {
		return envelope.InvalidRequest()
	}
	v, e := h.Conversation.AcknowledgeFrame(ctx, envelope.Uint(in.Sequence))
	return envelope.ShapedResult("ChatFrameAckResult", wire.ChatFrameAckResult{Status: v}, e)
}
