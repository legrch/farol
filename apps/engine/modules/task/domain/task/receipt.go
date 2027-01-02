package task

import "github.com/legrch/farol/apps/engine/modules/task/domain"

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
		return Receipt{
			State: Uncertain,
			Code:  NeverKnown,
		}
	}
	return r
}

// ValidFor checks a settled receipt against the recorded progress.
func (r Receipt) ValidFor(i Intent, lineage Reference) bool {
	if r.State == Rejected {
		return lineage == (Reference{}) && ID(r.Code) && r.Reference == (Reference{}) && r.Lifecycle == "" && r.Result == "" && !r.CancelRequested
	}
	if r.State != Known || r.Code != "" || !r.Reference.Complete(i.Binding.Provider) {
		return false
	}
	if i.Action == Deliver {
		return r.Reference == i.Expected && r.Lifecycle == "" && r.Result == "" && !r.CancelRequested
	}
	if !i.accepts(lineage, r.Reference) {
		return false
	}
	if i.Action == Message || i.Action == Cancel {
		return r.control(i)
	}
	return r.Lifecycle.observed(r.Result) && !r.CancelRequested
}

func (r Receipt) control(i Intent) bool {
	return r.Reference == i.Expected && r.Lifecycle == Running && r.Result == "" && r.CancelRequested == (i.Action == Cancel)
}

// Settlement returns the lineage to keep with a final receipt.
func (r Receipt) Settlement(i Intent, lineage Reference) (Reference, error) {
	if r.State == Uncertain || r.State == Rejected && !r.RefusesAfter(i.Action, lineage) {
		return Reference{}, domain.ErrUnknown
	}
	if r.State == Rejected {
		// A create kept back before its first turn may have an empty thread.
		// Stored refusals carry no lineage.
		lineage = Reference{}
	}
	if !r.ValidFor(i, lineage) {
		return Reference{}, domain.ErrIdentity
	}
	return lineage, nil
}
