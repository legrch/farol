package browser

import (
	"errors"

	"github.com/legrch/farol/pkg/envelope"
)

var (
	// errRequest is a reply to another command than its call names.
	errRequest = errors.New("browser_request_invalid")
	// errUnavailable is a poll that no command can answer.
	errUnavailable = errors.New("browser_poll_unavailable")
	// errRefused is a reply that no command takes.
	errRefused = errors.New("browser_reply_unread")
)

// refusal maps what was refused. Every other error stays unknown.
func refusal(err error) (*envelope.Outcome, error) {
	switch {
	case errors.Is(err, errRequest):
		return envelope.InvalidRequest()
	case errors.Is(err, errUnavailable):
		return &envelope.Outcome{
			Status: "unavailable",
			Code:   "browser_exchange_unavailable",
		}, nil
	case errors.Is(err, errRefused):
		return &envelope.Outcome{
			Status: "refused",
			Code:   "browser_reply_refused",
		}, nil
	}
	return nil, err
}
