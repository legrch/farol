package check

import (
	"context"
	"errors"

	domain "github.com/legrch/farol/apps/engine/modules/computer/domain/connector"
	"github.com/legrch/farol/pkg/envelope"
)

// errRequest is a request that the wire admits and a method does not.
var errRequest = errors.New("invalid request of a connection check")

// refusal maps the closed connection-check classes to their outcome codes. A
// check refused by a start under way answers as the desktop does. The order is
// observable: a refusal wins over an unknown outcome, and an unrecorded Send
// over a plain unknown.
func refusal(err error) (*envelope.Outcome, error) {
	var cause domain.CheckRefusal
	switch {
	case errors.Is(err, errRequest):
		return envelope.InvalidRequest()
	case errors.As(err, &cause):
		// Why the check may not begin, in the code the owner is shown.
		return &envelope.Outcome{Status: "refused", Code: cause.Error()}, nil
	case errors.Is(err, domain.ErrBusy):
		return &envelope.Outcome{Status: "refused", Code: "CHATGPT_TASK_IN_PROGRESS"}, nil
	case errors.Is(err, domain.ErrRefused):
		return &envelope.Outcome{Status: "refused", Code: "computer_connection_check_refused"}, nil
	case errors.Is(err, domain.ErrSendUnrecorded):
		return &envelope.Outcome{Status: "unknown", Code: "computer_connection_check_send_unrecorded"}, nil
	case errors.Is(err, domain.ErrUnknown):
		return &envelope.Outcome{Status: "unknown", Code: "computer_connection_check_unknown"}, nil
	default:
		// An unexpected native, journal or publication error does not prove
		// that a known effect was not dispatched.
		return envelope.Result(nil, err)
	}
}

// ended answers a call that ended before the owner was asked: nothing was done.
func ended[Body any](*Body) error { return context.Canceled }
