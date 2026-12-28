package turn

import (
	"errors"

	"github.com/legrch/farol/apps/engine/modules/chat/app/ports/capability"
	turnsvc "github.com/legrch/farol/apps/engine/modules/chat/app/services/turn"
	conversation "github.com/legrch/farol/apps/engine/modules/chat/contracts/conversation"
	"github.com/legrch/farol/pkg/envelope"
)

func refusal(code string) error { return &turnsvc.Refusal{Code: code} }

// outcome maps an answer of the service. A start that is known to have admitted
// nothing is refused, and a handle that names no turn makes the request invalid.
// Every other error stays unknown.
func outcome(shape string, value any, err error) (*envelope.Outcome, error) {
	var refused *turnsvc.Refusal
	switch {
	case errors.As(err, &refused):
		return &envelope.Outcome{Status: "refused", Code: refused.Code}, nil
	case errors.Is(err, turnsvc.ErrHandleRefused):
		return envelope.InvalidRequest()
	}
	return envelope.ShapedResult(shape, value, err)
}

// unread is the answer of a read that failed. One that met a busy owner is a clean
// refusal, so the caller may ask again instead of treating the answer as lost.
func unread(shape string, err error) (*envelope.Outcome, error) {
	if errors.Is(err, capability.ErrBusy) {
		return &envelope.Outcome{Status: "refused", Code: conversation.BusyCode}, nil
	}
	return outcome(shape, nil, err)
}
