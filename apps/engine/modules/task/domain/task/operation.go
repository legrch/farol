package task

import (
	"github.com/legrch/farol/apps/engine/modules/task/domain"
)

type Intent struct {
	// Omit zero to preserve fingerprints of the existing unowned preparation.
	Admission                   AdmissionBinding `json:",omitzero"`
	OperationID, TaskID, Digest string
	Action                      Action
	Binding                     Binding
	Parent                      Parent
	Expected                    Reference
	// ExactDispatchID is opt-in Cancel/Deliver scope. Expected already retains
	// its full provider reference. Omit zero preserves all legacy journal bytes.
	ExactDispatchID string `json:",omitzero"`
}

// Operation keeps the admitted identity and the state it may change together.
type Operation struct {
	prepared Task
	intent   Intent
}

func (before Task) Prepare(intent Intent, selected AdmissionBinding) (Operation, error) {
	if !before.valid() {
		return Operation{}, domain.ErrInvalid
	}
	if before.id != intent.TaskID || before.binding != intent.Binding || before.parent != intent.Parent || before.run.Reference != intent.Expected {
		return Operation{}, domain.ErrIdentity
	}
	if selected == (AdmissionBinding{}) {
		return Operation{before, intent}, nil
	}
	if before.id != selected.TaskID || intent.TaskID != selected.TaskID {
		return Operation{}, domain.ErrIdentity
	}
	intent.Admission = selected
	switch intent.Action {
	case Create:
		if before.admission != (ExecutionAdmission{}) {
			return Operation{}, domain.ErrState
		}
		before.admission = ExecutionAdmission{Binding: selected, State: AdmissionActive}
	case Continue, Resume:
		if !before.CanAdvance(selected, "") {
			return Operation{}, domain.ErrState
		}
		before.admission = ExecutionAdmission{Binding: selected, State: AdmissionActive}
	default:
		if before.admission.Binding != selected {
			return Operation{}, domain.ErrIdentity
		}
		if intent.Action == Message && before.admission.State != AdmissionActive {
			return Operation{}, domain.ErrState
		}
		if intent.Action == Cancel {
			before.admission.State = AdmissionRevoked
		}
	}
	return Operation{before, intent}, nil
}

// Pending is an operation that the journal still holds open. It was
// prepared when it was recorded.
func Pending(recorded Task, intent Intent) Operation {
	return Operation{recorded, intent}
}

func (t Operation) Prepared() (Task, Intent) {
	return t.prepared, t.intent
}

// CheckReceipt runs while the progress recorder is sealed. A receipt cannot
// contradict a reference that the journal has already recorded.
func (t Operation) CheckReceipt(lineage Reference, r Receipt) error {
	switch r.State {
	case Known:
		if !lineage.Extend(r.Reference, t.intent.Binding.Provider) {
			return domain.ErrIdentity
		}
	case Rejected:
		if !r.RefusesAfter(t.intent.Action, lineage) {
			return domain.ErrIdentity
		}
	}
	return nil
}

func (t Operation) Apply(r Receipt) (Task, error) {
	before, intent := t.prepared, t.intent
	if before.id == "" {
		return before, domain.ErrInvalid
	}
	if intent.Action == Deliver {
		if r.State == Known && r.Reference == before.run.Reference || r.State == Rejected && ID(r.Code) {
			before.run.DeliveryDispatchID = before.run.DispatchID
			return before, nil
		}
		return before, domain.ErrIdentity
	}
	next := before
	if r.State == Rejected {
		if !ID(r.Code) {
			return before, domain.ErrInvalid
		}
		if intent.Action == Create {
			next.run.Lifecycle = Refused
		}
		return next.closed(), nil
	}
	if r.State != Known || !r.Reference.Complete(intent.Binding.Provider) {
		return before, domain.ErrIdentity
	}
	switch intent.Action {
	case Create, Continue, Resume:
		run, err := intent.Launch(r)
		if err != nil {
			return before, err
		}
		next.run = run
	case Message:
		if r.Reference != intent.Expected || r.Lifecycle != Running || r.Result != "" || r.CancelRequested {
			return before, domain.ErrIdentity
		}
	case Cancel:
		if r.Reference != intent.Expected || r.Lifecycle != Running || !r.CancelRequested || r.Result != "" {
			return before, domain.ErrIdentity
		}
		// Cancellation acknowledgement is only requested, never terminal proof.
		next.run.CancelRequested = true
	default:
		return before, domain.ErrInvalid
	}
	return next.closed(), nil
}

func validResult(text string) bool {
	return text == "" || Text(text, 65536)
}

func (next Task) closed() Task {
	if next.admission.Binding == (AdmissionBinding{}) {
		return next
	}
	if next.admission.State != AdmissionRevoked && (next.run.Lifecycle.Terminal() || next.run.Lifecycle == Refused) {
		next.admission.State = AdmissionClosed
	}
	return next
}

// Accepts binds progress to this dispatch before the journal records it.
func (t Operation) Accepts(lineage, ref Reference) bool {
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
