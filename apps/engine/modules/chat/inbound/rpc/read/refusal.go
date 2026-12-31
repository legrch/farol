package read

import (
	"context"
	"errors"

	"github.com/legrch/farol/apps/engine/kernel/domain/failure"
	"github.com/legrch/farol/pkg/envelope"
)

// unconfirmed is the code of an unknown answer that names none of its own.
const unconfirmed = "CHATGPT_CONVERSATION_UNCONFIRMED"

// errRequest is a request that the wire admits and this adapter does not.
var errRequest = errors.New("chat_read_request_invalid")

// refusal is the closed answer to a call that was not done. Its kind says
// whether something may have happened; a failure of no kind may have.
func refusal(err error) (*envelope.Outcome, error) {
	if errors.Is(err, errRequest) {
		return envelope.InvalidRequest()
	}
	code := unconfirmed
	var own *failure.Error
	if errors.As(err, &own) {
		code = own.Code()
	}
	if failure.Of(err) == failure.Refused {
		return &envelope.Outcome{Status: "refused", Code: code}, nil
	}
	return &envelope.Outcome{Status: "unknown", Code: code}, nil
}

// ended answers a call that ended before the owner was asked. Nothing was done,
// and the desktop reads it as unknown.
func ended[Body any](*Body) error {
	return context.Canceled
}
