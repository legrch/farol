package turn

import (
	"context"
	"encoding/json"
	"errors"

	turnsvc "github.com/legrch/farol/apps/engine/modules/chat/app/services/turn"
	"github.com/legrch/farol/apps/engine/modules/chat/domain/stream"
	chatv1 "github.com/legrch/farol/gen/chat/v1"
	wire "github.com/legrch/farol/gen/desktop/v1"
	"github.com/legrch/farol/pkg/envelope"
	"github.com/legrch/farol/pkg/invocation"
	"github.com/legrch/farol/pkg/ipc"
)

var errFrameInvalid = errors.New("chat_frame_invalid")

var listing = invocation.Call[wire.ChatEventsRequest, *chatv1.TurnFrames]{
	Request: "ChatEventsRequest", Response: "ChatFrames", Ended: ended[wire.ChatEventsRequest],
	Result: func(out *chatv1.TurnFrames) (any, error) {
		frames := make([]wire.ChatFrame, 0, len(out.GetFrames()))
		for _, f := range out.GetFrames() {
			frames = append(frames, wire.ChatFrame{Sequence: envelope.Decimal(f.GetSequence()), Kind: f.GetKind(), Data: json.RawMessage(f.GetData())})
		}
		return wire.ChatFrames{Frames: frames}, nil
	},
}

// Events reads the frames that follow a sequence.
func (s *Server) Events(ctx context.Context, in *chatv1.TurnEventsRequest) (*chatv1.TurnFrames, error) {
	// An empty batch would read as "no frames yet" beside a finished turn, so a
	// busy read is refused and the caller asks again at the same cursor.
	out, err := s.turns.Events(ctx, turnsvc.EventsQuery{Handle: in.GetHandleId(), After: in.GetAfterSequence()})
	if err != nil {
		return nil, err
	}
	frames := make([]*chatv1.TurnFrame, 0, len(out.Frames))
	for _, f := range out.Frames {
		frame, err := named(f)
		if err != nil {
			return nil, err
		}
		frames = append(frames, frame)
	}
	return &chatv1.TurnFrames{Frames: frames}, nil
}

// named names a frame by the type its own bytes carry.
func named(f stream.Frame) (*chatv1.TurnFrame, error) {
	var event struct {
		Type string `json:"type"`
	}
	if ipc.ValidateJSON(f.Data) != nil || json.Unmarshal(f.Data, &event) != nil {
		return nil, errFrameInvalid
	}
	return &chatv1.TurnFrame{Sequence: f.Sequence, Kind: event.Type, Data: append([]byte(nil), f.Data...)}, nil
}
