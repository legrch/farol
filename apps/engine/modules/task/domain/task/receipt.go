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

// Turn keeps the admitted identity and the state it may change together.
type Turn struct {
	prepared Task
	intent   Intent
}

func (before Task) Prepare(intent Intent, selected AdmissionBinding) (Turn, error) {
	if !before.valid() {
		return Turn{}, ErrInvalid
	}
	if before.ID != intent.TaskID || before.Binding != intent.Binding || before.Parent != intent.Parent || before.Reference != intent.Expected {
		return Turn{}, ErrIdentity
	}
	if selected == (AdmissionBinding{}) {
		return Turn{before, intent}, nil
	}
	if before.ID != selected.TaskID || intent.TaskID != selected.TaskID {
		return Turn{}, ErrIdentity
	}
	intent.Admission = selected
	switch intent.Action {
	case Create:
		if before.Admission != (ExecutionAdmission{}) {
			return Turn{}, ErrState
		}
		before.Admission = ExecutionAdmission{Binding: selected, State: AdmissionActive}
	case Continue, Resume:
		if !selected.Advances(before.Admission.Binding) || before.Admission.State == AdmissionActive {
			return Turn{}, ErrState
		}
		before.Admission = ExecutionAdmission{Binding: selected, State: AdmissionActive}
	default:
		if before.Admission.Binding != selected {
			return Turn{}, ErrIdentity
		}
		if intent.Action == Message && before.Admission.State != AdmissionActive {
			return Turn{}, ErrState
		}
		if intent.Action == Cancel {
			before.Admission.State = AdmissionRevoked
		}
	}
	return Turn{before, intent}, nil
}

// Pending is the turn of an operation that the journal still holds open. It was
// prepared when it was recorded.
func Pending(recorded Task, intent Intent) Turn { return Turn{recorded, intent} }

func (t Turn) Prepared() (Task, Intent) { return t.prepared, t.intent }

// CheckReceipt runs while the progress recorder is sealed. A receipt cannot
// contradict a reference that the journal has already recorded.
func (t Turn) CheckReceipt(lineage Reference, r Receipt) error {
	switch r.State {
	case Known:
		if !lineage.Extend(r.Reference, t.intent.Binding.Provider) {
			return ErrIdentity
		}
	case Rejected:
		if !r.RefusesAfter(t.intent.Action, lineage) {
			return ErrIdentity
		}
	}
	return nil
}

func (t Turn) Apply(r Receipt) (Task, error) {
	before, intent := t.prepared, t.intent
	if before.ID == "" {
		return before, ErrInvalid
	}
	if intent.Action == Deliver {
		if r.State == Known && r.Reference == before.Reference || r.State == Rejected && ID(r.Code) {
			before.DeliveryDispatchID = before.DispatchID
			return before, nil
		}
		return before, ErrIdentity
	}
	next := before
	if r.State == Rejected {
		if !ID(r.Code) {
			return before, ErrInvalid
		}
		if intent.Action == Create {
			next.Lifecycle = Refused
		}
		return next.closed(), nil
	}
	if r.State != Known || !r.Reference.Complete(intent.Binding.Provider) || (intent.Binding.Provider == Claude && (intent.Action == Create || intent.Action == Resume) && r.Reference.InvocationID != intent.OperationID) {
		return before, ErrIdentity
	}
	switch intent.Action {
	case Create, Continue, Resume:
		if !r.Lifecycle.Valid() || r.Lifecycle == Unknown || r.Lifecycle == Refused || !validResult(r.Result) {
			return before, ErrInvalid
		}
		if intent.Action != Create && (!intent.Expected.SameSession(r.Reference, intent.Binding.Provider) || intent.Expected == r.Reference) {
			return before, ErrIdentity
		}
		next.Reference, next.Lifecycle, next.Result, next.DispatchID, next.CancelRequested = r.Reference, r.Lifecycle, r.Result, intent.OperationID, false
		next.DeliveryDispatchID = ""
	case Message:
		if r.Reference != intent.Expected || r.Lifecycle != Running || r.Result != "" || r.CancelRequested {
			return before, ErrIdentity
		}
	case Cancel:
		if r.Reference != intent.Expected || r.Lifecycle != Running || !r.CancelRequested || r.Result != "" {
			return before, ErrIdentity
		}
		// Cancellation acknowledgement is only requested, never terminal proof.
		next.CancelRequested = true
	default:
		return before, ErrInvalid
	}
	return next.closed(), nil
}
func validResult(text string) bool { return text == "" || Text(text, 65536) }
func (next Task) closed() Task {
	if next.Admission.Binding == (AdmissionBinding{}) {
		return next
	}
	if next.Admission.State != AdmissionRevoked && (next.Lifecycle.Terminal() || next.Lifecycle == Refused) {
		next.Admission.State = AdmissionClosed
	}
	return next
}

// Accepts binds progress to this dispatch before the journal records it.
func (t Turn) Accepts(lineage, ref Reference) bool {
	intent := t.intent
	if !lineage.Extend(ref, intent.Binding.Provider) {
		return false
	}
	if intent.Binding.Provider == Claude && (intent.Action == Create || intent.Action == Resume) && ref.InvocationID != "" && ref.InvocationID != intent.OperationID {
		return false
	}
	if intent.Action != Create && !intent.Expected.SameSession(ref, intent.Binding.Provider) {
		return false
	}
	switch intent.Action {
	case Message, Cancel:
		return ref == intent.Expected
	case Continue, Resume:
		return ref != intent.Expected
	default:
		return intent.Action == Create
	}
}

func (r Receipt) ValidResult() bool { return validResult(r.Result) }

func (t Task) CanObserve(pending string) bool { return pending == "" && t.Lifecycle == Running }

func (t Task) Observe(ref Reference, state Lifecycle, result string) (Task, error) {
	if t.Lifecycle != Running || ref != t.Reference || !state.Valid() || state == Unknown || state == Refused || !validResult(result) {
		return t, ErrIdentity
	}
	t.Lifecycle, t.Result = state, result
	return t.closed(), nil
}
