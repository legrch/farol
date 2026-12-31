package task

type ReceiptState string

const (
	Known     ReceiptState = "known"
	Uncertain ReceiptState = "outcome_unknown"
	Rejected  ReceiptState = "refused"
)

type Receipt struct {
	State           ReceiptState
	Code            string
	Reference       Reference
	Lifecycle       Lifecycle
	Result          string
	CancelRequested bool
}

// NeverKnown is the code of a message or a stop whose outcome nobody will learn:
// its turn ended, or a later stop took its place. It is stored as a refusal, the
// one settled form without evidence, and told as Told says.
const NeverKnown = "TASK_OUTCOME_NEVER_KNOWN"

// NotStarted is the code of a create that asked for no turn.
const NotStarted = "TASK_TURN_NOT_STARTED"

// NotSent is the code of an effect that Farol itself kept back before its first
// byte: Codex was never asked for it.
const NotSent = "TASK_NOT_SENT"

// RefusesAfter says whether a refusal can settle an effect that recorded at. What
// the provider made speaks against one. A create that was NotSent may have its
// thread: that alone runs nothing.
func (r Receipt) RefusesAfter(action Action, at Reference) bool {
	return r.State == Rejected && (at == (Reference{}) || r.Code == NotSent && action == Create && at == (Reference{ThreadID: at.ThreadID}))
}

// Told is what a stored receipt says to anybody. One that is NeverKnown may have
// had its effect, so it is unknown and never a refusal. Its code says that asking
// again brings no other answer.
func (r Receipt) Told() Receipt {
	if r.State == Rejected && r.Code == NeverKnown {
		return Receipt{State: Uncertain, Code: NeverKnown}
	}
	return r
}

func (r Receipt) ValidResult() bool {
	return validResult(r.Result)
}
