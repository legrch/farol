package evidence

import (
	"context"
	"errors"

	"github.com/legrch/farol/apps/engine/kernel/domain/failure"
	"github.com/legrch/farol/pkg/envelope"
)

// codeUnknown answers a command about which nothing can be said: the file may
// be there.
const codeUnknown = "SUPPORT_EXPORT_OUTCOME_UNKNOWN"

// errWriter is a request under a name that no writer of the log has.
var errWriter = errors.New("support_writer_refused")

// refusal is the closed answer to a command that was not done. A refused failure
// keeps its code; any other leaves the file unknown.
func refusal(err error) (*envelope.Outcome, error) {
	switch {
	case errors.Is(err, errWriter):
		return envelope.InvalidRequest()
	case failure.Of(err) == failure.Refused:
		return envelope.Result(nil, err)
	}
	return &envelope.Outcome{Status: "unknown", Code: codeUnknown}, nil
}

// ended answers a call that ended before the publisher was asked. Its operation
// ID is already spent, so what became of that operation is not known by it.
func ended[Body any](*Body) error {
	return context.Canceled
}
