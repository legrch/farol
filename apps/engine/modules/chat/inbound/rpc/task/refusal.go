package task

import "github.com/legrch/farol/pkg/envelope"

// ledgerFailed is what is said of a failure that names no code of its own.
const ledgerFailed = "CHATGPT_TASK_JOURNAL_FAILED"

// failed tells one step's failure as a call's own would be: whether it may have
// written, and its code.
func failed(why error) (status, code string) {
	refused, err := envelope.Refusal(why)
	switch {
	case err != nil:
		return "unknown", ledgerFailed
	case refused.Status == "unknown":
		return "unknown", refused.Code
	}
	return "refused", refused.Code
}
