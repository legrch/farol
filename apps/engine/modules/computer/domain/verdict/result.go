package verdict

// OutcomePending is the word of an operation that was begun and has not ended.
const OutcomePending = Pending

// Settled is the outcome and the code that the desktop's observers write for an
// operation that did not do what was asked and answered code; an empty code is
// one that did. lost says that the end of what it sent is not known, which
// outranks whatever the code alone would say. A code that says "done" of an
// operation that failed reads as unknown.
func Settled(code string, lost bool) (outcome, recorded string) {
	switch class := outcomes[code]; {
	case code == "" && !lost:
		return Done, ""
	case code == "":
		return Unknown, ""
	case class == "":
		return Unknown, Unmapped
	case lost, class == Done:
		return Unknown, code
	default:
		return class, code
	}
}

// SchemaRefused is the outcome of a Codex check whose schema proof refused with
// code: the files of the one proof that could not be confirmed say nothing.
func SchemaRefused(code string) string {
	if code == "CODEX_HOST_TASK_SOURCE_UNCONFIRMED" {
		return Unknown
	}
	return Refused
}
