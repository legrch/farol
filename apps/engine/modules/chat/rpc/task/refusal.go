package task

import (
	"errors"

	"github.com/legrch/farol/apps/engine/kernel/domain/failure"
	"github.com/legrch/farol/pkg/envelope"
)

// ledgerFailed is what is said of a failure that names no code of its own.
const ledgerFailed = "CHATGPT_TASK_JOURNAL_FAILED"

// refusal is the closed answer to a call that was not done. The code is the
// failure's own; its kind says whether something may have been written. Any
// other failure stays an error, which the server reports as unknown.
func refusal(err error) (*envelope.Outcome, error) {
	var own *failure.Error
	if !errors.As(err, &own) {
		return nil, err
	}
	status := "refused"
	switch own.Kind() {
	case failure.Unavailable:
		status = "unavailable"
	case failure.Unknown:
		status = "unknown"
	}
	return &envelope.Outcome{Status: status, Code: own.Code()}, nil
}

// failed tells one step's failure as a call's own would be: whether it may have
// written, and its code.
func failed(why error) (status, code string) {
	refused, err := refusal(why)
	switch {
	case err != nil:
		return "unknown", ledgerFailed
	case refused.Status == "unknown":
		return "unknown", refused.Code
	}
	return "refused", refused.Code
}
