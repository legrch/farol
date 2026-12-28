package turn

import (
	"context"
	"encoding/json"
	"errors"

	turnsvc "github.com/legrch/farol/apps/engine/modules/chat/app/services/turn"
	"github.com/legrch/farol/apps/engine/modules/chat/domain/stream"
	wire "github.com/legrch/farol/gen/desktop/v1"
	"github.com/legrch/farol/pkg/envelope"
	"github.com/legrch/farol/pkg/ipc"
)

var errFrameInvalid = errors.New("chat_frame_invalid")

func (s *Ingress) serveResult(ctx context.Context, r envelope.Request) (*envelope.Outcome, error) {
	var in wire.ChatHandleRequest
	if r.OperationID != "" || envelope.DecodeBody(r, "ChatHandleRequest", &in) != nil {
		return envelope.InvalidRequest()
	}
	out, err := s.turns.Read(ctx, turnsvc.ReadQuery{Handle: in.HandleId})
	if err != nil {
		return unread("ChatResult", err)
	}
	v := out.Result
	return envelope.ShapedResult("ChatResult", wire.ChatResult{Handle: wireHandle(in.HandleId, out.Binding), ConversationId: v.ProviderConversationID, UserTurnId: v.ProviderUserTurnID, ReplyId: v.ProviderReplyID, ResultId: v.ResultID, Evidence: wireEvidence(v.Evidence), Phase: v.Phase, Outcome: v.Outcome, Code: v.Code, Text: v.Text, Complete: v.Complete, Acknowledged: v.Acknowledged}, nil)
}

func (s *Ingress) serveEvents(ctx context.Context, r envelope.Request) (*envelope.Outcome, error) {
	var in wire.ChatEventsRequest
	if r.OperationID != "" || envelope.DecodeBody(r, "ChatEventsRequest", &in) != nil {
		return envelope.InvalidRequest()
	}
	// An empty batch would read as "no frames yet" beside a finished turn, so a
	// busy read is refused and the caller asks again at the same cursor.
	out, err := s.turns.Events(ctx, turnsvc.EventsQuery{Handle: in.HandleId, After: envelope.Uint(in.AfterSequence)})
	if err != nil {
		return unread("ChatFrames", err)
	}
	frames := make([]wire.ChatFrame, 0, len(out.Frames))
	for _, f := range out.Frames {
		frame, err := wireFrame(f)
		if err != nil {
			return nil, err
		}
		frames = append(frames, *frame)
	}
	return envelope.ShapedResult("ChatFrames", wire.ChatFrames{Frames: frames}, nil)
}

// wireFrame names a frame by the type its own bytes carry.
func wireFrame(f stream.Frame) (*wire.ChatFrame, error) {
	var event struct {
		Type string `json:"type"`
	}
	if ipc.ValidateJSON(f.Data) != nil || json.Unmarshal(f.Data, &event) != nil {
		return nil, errFrameInvalid
	}
	return &wire.ChatFrame{Sequence: envelope.Decimal(f.Sequence), Kind: event.Type, Data: append(json.RawMessage(nil), f.Data...)}, nil
}
