package turn

import (
	"errors"

	conversation "github.com/legrch/farol/apps/engine/modules/chat/contracts/conversation"
	"github.com/legrch/farol/transport/desktop"
)

// busy reports the Chat owner's one failure that loses nothing: work in flight
// held the request off.
func busy(err error) bool {
	var failed *conversation.Failure
	return errors.As(err, &failed) && failed.Code == conversation.BusyCode
}

// refusal is an explicit known refusal. Post-grant cancellation and unexpected
// errors are never of this type and remain unknown.
type refusal string

func (e refusal) Error() string { return string(e) }

// busyRead is the answer of a read that met a busy owner: a clean refusal, so
// the caller may ask again instead of treating the answer as lost.
func busyRead() (*desktop.Outcome, error) {
	return &desktop.Outcome{Status: "refused", Code: conversation.BusyCode}, nil
}

func outcome(shape string, value any, err error) (*desktop.Outcome, error) {
	var refused refusal
	if errors.As(err, &refused) {
		return &desktop.Outcome{Status: "refused", Code: refused.Error()}, nil
	}
	return desktop.ShapedResult(shape, value, err)
}
