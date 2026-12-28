package update

import (
	"context"
	"errors"

	owner "github.com/legrch/farol/apps/engine/modules/release/app/services/update"
	"github.com/legrch/farol/pkg/envelope"
)

// What the wire admits and the updater does not take. Its other refusals are the
// errors of the service.
var (
	errRequest        = errors.New("release_update_request_invalid")
	errNotOutstanding = errors.New("update_effect_not_outstanding")
	errMismatched     = errors.New("update_answer_mismatched")
)

// codePending is a command that still runs, or one whose end nobody waited for.
const codePending = "update_command_pending"

// refusal answers what the updater did not confirm. A refusal says that nothing
// ran. A command that is still running, or ended without a confirmed result, is
// unknown and never a refusal. Any other error stays one, which the server
// reports as unknown.
func refusal(err error) (*envelope.Outcome, error) {
	switch {
	case errors.Is(err, errRequest):
		return envelope.InvalidRequest()
	case errors.Is(err, owner.ErrUnavailable), errors.Is(err, owner.ErrClosed):
		return &envelope.Outcome{Status: "unavailable", Code: err.Error()}, nil
	case errors.Is(err, owner.ErrOccupied), errors.Is(err, owner.ErrNotOpen), errors.Is(err, owner.ErrPortsMismatch),
		errors.Is(err, errNotOutstanding), errors.Is(err, errMismatched):
		return &envelope.Outcome{Status: "refused", Code: err.Error()}, nil
	case errors.Is(err, owner.ErrFailed), errors.Is(err, owner.ErrUnconfirmed):
		return &envelope.Outcome{Status: "unknown", Code: err.Error()}, nil
	case errors.Is(err, context.DeadlineExceeded), errors.Is(err, context.Canceled):
		return &envelope.Outcome{Status: "unknown", Code: codePending}, nil
	}
	return nil, err
}

// ended answers a call that ended before the updater was asked: nothing was done,
// and the desktop reads it as unknown.
func ended[Body any](*Body) error { return context.Canceled }
