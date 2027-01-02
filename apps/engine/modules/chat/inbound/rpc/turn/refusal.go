package turn

import (
	"errors"

	capabilityport "github.com/legrch/farol/apps/engine/modules/chat/app/ports/capability"
	"github.com/legrch/farol/apps/engine/modules/chat/domain"
	conversationpeer "github.com/legrch/farol/apps/engine/modules/chat/inbound/peers/conversation"
	"github.com/legrch/farol/pkg/envelope"
)

// refusal maps a failure of the owner. A start that is known to have admitted
// nothing is refused, and a handle that names no turn, or a look without
// time for it, makes the request invalid.
// Every other error stays unknown.
func refusal(err error) (*envelope.Outcome, error) {
	var refused *domain.TurnRefusal
	switch {
	case errors.As(err, &refused):
		return &envelope.Outcome{
			Status: "refused",
			Code:   refused.Code,
		}, nil
	case errors.Is(err, capabilityport.ErrNoTime), errors.Is(err, capabilityport.ErrHandleRefused):
		return envelope.InvalidRequest()
	}
	return nil, err
}

// unread is the answer of a read that failed. One that met a busy owner is a clean
// refusal, so the caller may ask again instead of treating the answer as lost.
func unread(err error) (*envelope.Outcome, error) {
	if errors.Is(err, capabilityport.ErrBusy) {
		return &envelope.Outcome{
			Status: "refused",
			Code:   string(conversationpeer.Busy),
		}, nil
	}
	return refusal(err)
}

// uncreated is the answer of an admission that failed. It stays unknown, whatever
// the failure says of itself: the turn may exist.
func uncreated(err error) (*envelope.Outcome, error) {
	return nil, err
}
