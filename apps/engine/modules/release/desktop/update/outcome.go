package update

import (
	"context"
	"encoding/json"
	"errors"

	owner "github.com/legrch/farol/apps/engine/modules/release/app/services/update"
	"github.com/legrch/farol/pkg/envelope"
)

// The words of the adapter's own refusals. Those of the service are its errors.
const (
	codeNotOpen        = "update_not_open"
	codePortsMismatch  = "update_ports_mismatch"
	codePending        = "update_command_pending"
	codeNotOutstanding = "update_effect_not_outstanding"
	codeMismatched     = "update_answer_mismatched"
)

func refused(code string) (*envelope.Outcome, error) {
	return &envelope.Outcome{Status: "refused", Code: code}, nil
}

// notOpen refuses a method before open. Nothing ran.
func notOpen() (*envelope.Outcome, error) { return refused(codeNotOpen) }

// failed answers what the service did not confirm. A refusal says that nothing
// ran. A command that is still running, or ended without a confirmed result, is
// unknown and never a refusal. Any other error stays one, which the server
// reports as unknown.
func failed(err error) (*envelope.Outcome, error) {
	switch {
	case errors.Is(err, owner.ErrUnavailable), errors.Is(err, owner.ErrClosed):
		return &envelope.Outcome{Status: "unavailable", Code: err.Error()}, nil
	case errors.Is(err, owner.ErrOccupied):
		return refused(err.Error())
	case errors.Is(err, owner.ErrFailed), errors.Is(err, owner.ErrUnconfirmed):
		return &envelope.Outcome{Status: "unknown", Code: err.Error()}, nil
	case errors.Is(err, context.DeadlineExceeded), errors.Is(err, context.Canceled):
		return &envelope.Outcome{Status: "unknown", Code: codePending}, nil
	}
	return nil, err
}

// empty is the answer of a method that returns nothing.
func empty() (*envelope.Outcome, error) {
	return &envelope.Outcome{Status: "ok", Data: json.RawMessage(`{}`)}, nil
}

// completed answers a command without a result.
func completed(err error) (*envelope.Outcome, error) {
	if err != nil {
		return failed(err)
	}
	return empty()
}
