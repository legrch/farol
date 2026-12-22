package turn

import (
	"context"

	wire "github.com/legrch/farol/gen/desktop/v1"
	"github.com/legrch/farol/transport/desktop"
)

func (s *Ingress) serveCancel(ctx context.Context, r desktop.Request) (*desktop.Outcome, error) {
	var in wire.ChatHandleRequest
	if r.OperationID == "" || desktop.DecodeBody(r, "ChatHandleRequest", &in) != nil {
		return desktop.InvalidRequest()
	}
	h, e := s.Get(in.HandleId)
	if e != nil {
		return desktop.InvalidRequest()
	}
	return desktop.ShapedResult("Empty", wire.Empty{}, h.Conversation.Cancel(ctx))
}

func (s *Ingress) serveResume(ctx context.Context, r desktop.Request) (*desktop.Outcome, error) {
	var in wire.ChatHandleRequest
	if r.OperationID == "" || desktop.DecodeBody(r, "ChatHandleRequest", &in) != nil {
		return desktop.InvalidRequest()
	}
	h, e := s.Get(in.HandleId)
	if e != nil {
		return desktop.InvalidRequest()
	}
	return desktop.ShapedResult("Empty", wire.Empty{}, h.Conversation.Resume(ctx))
}

func (s *Ingress) serveResultAck(ctx context.Context, r desktop.Request) (*desktop.Outcome, error) {
	var in wire.ChatResultAck
	if r.OperationID == "" || desktop.DecodeBody(r, "ChatResultAck", &in) != nil {
		return desktop.InvalidRequest()
	}
	h, e := s.Get(in.HandleId)
	if e != nil {
		return desktop.InvalidRequest()
	}
	return desktop.ShapedResult("Empty", wire.Empty{}, h.Conversation.Acknowledge(ctx, in.ResultId))
}

func (s *Ingress) serveFrameAck(ctx context.Context, r desktop.Request) (*desktop.Outcome, error) {
	var in wire.ChatFrameAck
	if r.OperationID == "" || desktop.DecodeBody(r, "ChatFrameAck", &in) != nil {
		return desktop.InvalidRequest()
	}
	h, e := s.Get(in.HandleId)
	if e != nil {
		return desktop.InvalidRequest()
	}
	v, e := h.Conversation.AcknowledgeFrame(ctx, desktop.Uint(in.Sequence))
	return desktop.ShapedResult("ChatFrameAckResult", wire.ChatFrameAckResult{Status: v}, e)
}
