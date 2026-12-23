package audit

// The words an entry says its operation came to.
const (
	OutcomeDone    = "done"
	OutcomeRefused = "refused"
	OutcomeFailed  = "failed"
	OutcomeUnknown = "unknown"
	OutcomePending = "pending"
)

// unmapped is the code of an operation that answered a code no list has.
const unmapped = "OPERATION_CODE_UNMAPPED"

var classes = func() map[string]string {
	byCode := map[string]string{}
	for outcome, list := range map[string]string{
		OutcomeRefused: refusedList, OutcomeFailed: failedList, OutcomeUnknown: unknownList, OutcomePending: pendingList,
	} {
		for code := range set(list) {
			byCode[code] = outcome
		}
	}
	return byCode
}()

// Settled is the outcome and the code that the desktop's observers write for an
// operation that did not do what was asked and answered code; an empty code is
// one that did. lost says that the end of what it sent is not known, which
// outranks whatever the code alone would say. A code without a class of its own
// among the others reads as unknown.
func Settled(code string, lost bool) (outcome, recorded string) {
	switch class := classes[code]; {
	case code == "" && !lost:
		return OutcomeDone, ""
	case code == "":
		return OutcomeUnknown, ""
	case !codes[code]:
		return OutcomeUnknown, unmapped
	case lost, class == "":
		return OutcomeUnknown, code
	default:
		return class, code
	}
}
