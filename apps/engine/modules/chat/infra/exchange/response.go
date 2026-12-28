package exchange

import (
	"encoding/json"

	"github.com/legrch/farol/apps/engine/modules/chat/domain/bridge"
	wire "github.com/legrch/farol/gen/desktop/v1"
	"github.com/legrch/farol/pkg/ipc"
)

// decode reads the reply to a command of kind. Only the exact shape of that kind,
// in half a frame at most, is one.
func decode(kind string, raw []byte) (bridge.Reply, error) {
	if len(raw) > ipc.MaxFrameBytes/2 || ipc.ValidateJSON(raw) != nil {
		return nil, errReplyInvalid
	}
	shaped := func(name string, out any) error {
		if err := wire.Validate(name, raw); err != nil {
			return err
		}
		return json.Unmarshal(raw, out)
	}
	switch kind {
	case "prepare":
		var v wire.BrowserPrepared
		if err := shaped("BrowserPrepared", &v); err != nil {
			return nil, err
		}
		return bridge.PreparedReply{Saved: v.Saved, Readiness: v.Readiness, Binding: fromBinding(v.Binding), Code: v.Code}, nil
	case "verify-send":
		var v wire.BrowserVerified
		if err := shaped("BrowserVerified", &v); err != nil {
			return nil, err
		}
		return bridge.VerifiedReply{Verification: fromVerification(v.Verification)}, nil
	case "send":
		var v wire.BrowserSent
		if err := shaped("BrowserSent", &v); err != nil {
			return nil, err
		}
		return bridge.SentReply{Binding: fromBinding(v.Binding), VerificationID: v.VerificationId, Status: v.Status, Code: v.Code}, nil
	case "observe":
		var v wire.BrowserObserved
		if err := shaped("BrowserObserved", &v); err != nil {
			return nil, err
		}
		events := make([]bridge.Observation, len(v.Events))
		for i, e := range v.Events {
			events[i] = fromObservation(e)
		}
		return bridge.ObservedReply{Events: events, Gap: v.Gap}, nil
	case "cancel":
		var v wire.BrowserCancelled
		if err := shaped("BrowserCancelled", &v); err != nil {
			return nil, err
		}
		return bridge.CancelledReply{Binding: fromBinding(v.Binding), Status: v.Status, Code: v.Code}, nil
	case "dispose":
		var v wire.BrowserDisposed
		if err := shaped("BrowserDisposed", &v); err != nil {
			return nil, err
		}
		return bridge.DisposedReply{Lease: fromLease(v.Lease), Confirmed: v.Confirmed, Code: v.Code}, nil
	}
	return nil, errReplyInvalid
}

func fromObservation(v wire.BrowserObservation) bridge.Observation {
	return bridge.Observation{
		ProviderConversationID: v.ProviderConversationId,
		Binding:                fromBinding(v.Binding),
		Sequence:               number(v.Sequence),
		ObservedAtMillis:       number(v.ObservedAtMillis),
		Kind:                   v.Kind,
		Text:                   v.Text,
		Code:                   v.Code,
		UserTurnID:             v.UserTurnId,
		ReplyID:                v.ReplyId,
		SegmentID:              v.SegmentId,
	}
}
