package turn

import (
	"context"
	"errors"

	"github.com/legrch/farol/apps/engine/modules/chat/app/ports/capability"
	turnsvc "github.com/legrch/farol/apps/engine/modules/chat/app/services/turn"
	conversation "github.com/legrch/farol/apps/engine/modules/chat/inbound/peers/conversation"
	"github.com/legrch/farol/pkg/envelope"
)

// errRequest is a request that the wire admits and this adapter does not.
var errRequest = errors.New("chat_turn_request_invalid")

// refusal maps a failure of the owner. A start that is known to have admitted
// nothing is refused, and a handle that names no turn makes the request invalid.
// Every other error stays unknown.
func refusal(err error) (*envelope.Outcome, error) {
	var refused *turnsvc.Refusal
	switch {
	case errors.As(err, &refused):
		return &envelope.Outcome{Status: "refused", Code: refused.Code}, nil
	case errors.Is(err, errRequest), errors.Is(err, turnsvc.ErrHandleRefused):
		return envelope.InvalidRequest()
	}
	return nil, err
}

// unread is the answer of a read that failed. One that met a busy owner is a clean
// refusal, so the caller may ask again instead of treating the answer as lost.
func unread(err error) (*envelope.Outcome, error) {
	if errors.Is(err, capability.ErrBusy) {
		return &envelope.Outcome{Status: "refused", Code: conversation.BusyCode}, nil
	}
	return refusal(err)
}

// uncreated is the answer of an admission that failed. It stays unknown, whatever
// the failure says of itself: the turn may exist.
func uncreated(err error) (*envelope.Outcome, error) { return nil, err }

// ended answers a call that ended before the owner was asked. Nothing is said of
// what was done: the desktop reads it as unknown.
func ended[Body any](*Body) error { return context.Canceled }
