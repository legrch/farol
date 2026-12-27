package turn

import (
	"errors"

	conversation "github.com/legrch/farol/apps/engine/modules/chat/contracts/conversation"
	"github.com/legrch/farol/pkg/envelope"
)

// busy reports the Chat owner's one failure that loses nothing: work in flight
// held the request off.
func busy(err error) bool {
	var failed *conversation.Failure
	return errors.As(err, &failed) && failed.Code == conversation.BusyCode
}

// unavailable reports the Chat owner's failure that proves that no browser was
// given the command.
func unavailable(err error) bool {
	var failed *conversation.Failure
	return errors.As(err, &failed) && failed.Code == conversation.UnavailableCode
}

// refusal is an explicit known refusal. Post-grant cancellation and unexpected
// errors are never of this type and remain unknown.
type refusal string

func (e refusal) Error() string { return string(e) }

// busyRead is the answer of a read that met a busy owner: a clean refusal, so
// the caller may ask again instead of treating the answer as lost.
func busyRead() (*envelope.Outcome, error) {
	return &envelope.Outcome{Status: "refused", Code: conversation.BusyCode}, nil
}

func outcome(shape string, value any, err error) (*envelope.Outcome, error) {
	var refused refusal
	if errors.As(err, &refused) {
		return &envelope.Outcome{Status: "refused", Code: refused.Error()}, nil
	}
	return envelope.ShapedResult(shape, value, err)
}
