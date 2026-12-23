package audit

// OutcomePending is the word of an operation that was begun and has not ended.
const OutcomePending = pending

// Settled is the outcome and the code that the desktop's observers write for an
// operation that did not do what was asked and answered code; an empty code is
// one that did. lost says that the end of what it sent is not known, which
// outranks whatever the code alone would say. A code that says "done" of an
// operation that failed reads as unknown.
func Settled(code string, lost bool) (outcome, recorded string) {
	switch class := outcomes[code]; {
	case code == "" && !lost:
		return done, ""
	case code == "":
		return unknown, ""
	case class == "":
		return unknown, unmapped
	case lost, class == done:
		return unknown, code
	default:
		return class, code
	}
}
