package turn

import (
	"context"
	"encoding/json"
	"errors"

	wire "github.com/legrch/farol/gen/desktop/v1"
	"github.com/legrch/farol/pkg/envelope"
	"github.com/legrch/farol/pkg/ipc"
)

var errFrameInvalid = errors.New("chat_frame_invalid")

// Read-only intent observation. A queued/prepared not-dispatched handle can
// still Send later, so this result never releases an external replay guard.
func (s *Ingress) serveSubmission(ctx context.Context, r envelope.Request) (*envelope.Outcome, error) {
	var in wire.ChatHandleRequest
	if r.OperationID != "" || envelope.DecodeBody(r, "ChatHandleRequest", &in) != nil {
		return envelope.InvalidRequest()
	}
	h, e := s.Get(in.HandleId)
	if e != nil {
		return envelope.InvalidRequest()
	}
	state, e := h.Conversation.SubmissionState(ctx)
	return envelope.ShapedResult("ChatSubmissionState", wire.ChatSubmissionState{Handle: h.Wire(), State: string(state)}, e)
}

func (s *Ingress) serveResult(ctx context.Context, r envelope.Request) (*envelope.Outcome, error) {
	var in wire.ChatHandleRequest
	if r.OperationID != "" || envelope.DecodeBody(r, "ChatHandleRequest", &in) != nil {
		return envelope.InvalidRequest()
	}
	h, e := s.Get(in.HandleId)
	if e != nil {
		return envelope.InvalidRequest()
	}
	v, e := h.Conversation.Result(ctx)
	if busy(e) {
		return busyRead()
	}
	if e != nil {
		return nil, e
	}
	return envelope.ShapedResult("ChatResult", wire.ChatResult{Handle: h.Wire(), ConversationId: v.ConversationID, UserTurnId: v.UserTurnID, ReplyId: v.ReplyID, ResultId: v.ResultID, Evidence: wireEvidence(v.Evidence), Phase: v.Phase, Outcome: v.Outcome, Code: v.Code, Text: v.Text, Complete: v.Complete, Acknowledged: v.Acknowledged}, nil)
}

func (s *Ingress) serveEvents(ctx context.Context, r envelope.Request) (*envelope.Outcome, error) {
	var in wire.ChatEventsRequest
	if r.OperationID != "" || envelope.DecodeBody(r, "ChatEventsRequest", &in) != nil {
		return envelope.InvalidRequest()
	}
	h, e := s.Get(in.HandleId)
	if e != nil {
		return envelope.InvalidRequest()
	}
	// An empty batch would read as "no frames yet" beside a finished turn, so a
	// busy read is refused and the caller asks again at the same cursor.
	v, e := h.Conversation.Events(ctx, envelope.Uint(in.AfterSequence))
	if busy(e) {
		return busyRead()
	}
	if e != nil {
		return nil, e
	}
	frames := make([]wire.ChatFrame, 0, len(v))
	for _, f := range v {
		if ipc.ValidateJSON(f.JSON) != nil {
			return nil, errFrameInvalid
		}
		frames = append(frames, wire.ChatFrame{Sequence: envelope.Decimal(f.Sequence), Kind: f.Type, Data: append(json.RawMessage(nil), f.JSON...)})
	}
	return envelope.ShapedResult("ChatFrames", wire.ChatFrames{Frames: frames}, nil)
}
