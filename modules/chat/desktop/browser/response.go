package browser

import (
	"encoding/json"
	"errors"

	wire "github.com/legrch/farol/gen/desktop/v1"
	port "github.com/legrch/farol/modules/chat/app/port/browser"
	"github.com/legrch/farol/pkg/ipc"
	"github.com/legrch/farol/transport/desktop"
)

func decodeReply(kind string, raw json.RawMessage) (port.Reply, error) {
	if len(raw) > ipc.MaxFrameBytes/2 || ipc.ValidateJSON(raw) != nil {
		return nil, errors.New("browser_reply_invalid")
	}
	decode := func(name string, out any) error {
		if err := wire.Validate(name, raw); err != nil {
			return err
		}
		return json.Unmarshal(raw, out)
	}
	switch kind {
	case "prepare":
		var v wire.BrowserPrepared
		if err := decode("BrowserPrepared", &v); err != nil {
			return nil, err
		}
		return port.PreparedReply{Saved: v.Saved, Readiness: v.Readiness, Binding: fromBinding(v.Binding), Code: v.Code}, nil
	case "verify-send":
		var v wire.BrowserVerified
		if err := decode("BrowserVerified", &v); err != nil {
			return nil, err
		}
		return port.VerifiedReply{Verification: fromVerification(v.Verification)}, nil
	case "send":
		var v wire.BrowserSent
		if err := decode("BrowserSent", &v); err != nil {
			return nil, err
		}
		return port.SentReply{Binding: fromBinding(v.Binding), VerificationID: v.VerificationId, Status: v.Status, Code: v.Code}, nil
	case "observe":
		var v wire.BrowserObserved
		if err := decode("BrowserObserved", &v); err != nil {
			return nil, err
		}
		events := make([]port.Observation, len(v.Events))
		for i, e := range v.Events {
			events[i] = fromObservation(e)
		}
		return port.ObservedReply{Events: events, Gap: v.Gap}, nil
	case "cancel":
		var v wire.BrowserCancelled
		if err := decode("BrowserCancelled", &v); err != nil {
			return nil, err
		}
		return port.CancelledReply{Binding: fromBinding(v.Binding), Status: v.Status, Code: v.Code}, nil
	case "dispose":
		var v wire.BrowserDisposed
		if err := decode("BrowserDisposed", &v); err != nil {
			return nil, err
		}
		return port.DisposedReply{Lease: fromLease(v.Lease), Confirmed: v.Confirmed, Code: v.Code}, nil
	}
	return nil, errors.New("browser_reply_invalid")
}

func fromObservation(v wire.BrowserObservation) port.Observation {
	return port.Observation{
		ProviderConversationID: v.ProviderConversationId,
		Binding:                fromBinding(v.Binding),
		Sequence:               desktop.Uint(v.Sequence),
		ObservedAtMillis:       desktop.Uint(v.ObservedAtMillis),
		Kind:                   v.Kind,
		Text:                   v.Text,
		Code:                   v.Code,
		UserTurnID:             v.UserTurnId,
		ReplyID:                v.ReplyId,
		SegmentID:              v.SegmentId,
	}
}
