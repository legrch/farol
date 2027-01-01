package task

import (
	"github.com/legrch/farol/apps/engine/kernel/domain/digest"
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

func (i Intent) Valid() bool {
	if !ID(i.OperationID) || !ID(i.TaskID) || !digest.Valid(i.Digest) || !i.Binding.Valid() || !i.Parent.Valid() {
		return false
	}
	if i.Admission != (AdmissionBinding{}) && (!i.Admission.Valid() || i.Admission.TaskID != i.TaskID) {
		return false
	}
	if i.ExactDispatchID != "" && (!ID(i.ExactDispatchID) || i.Action != Cancel && i.Action != Deliver) {
		return false
	}
	if i.Action == Create {
		return i.Expected == (Reference{})
	}
	if !i.Expected.Complete(i.Binding.Provider) {
		return false
	}
	return i.Action == Continue && i.Binding.Provider == Codex || i.Action == Resume && i.Binding.Provider == Claude || i.Action == Message || i.Action == Cancel || i.Action == Deliver
}

// Matches checks the caller's task identity before looking up the current revision.
func (i Intent) Matches(prepared Task) bool {
	return i.boundTo(prepared) && prepared.admission.Binding == i.Admission
}

func (i Intent) boundTo(t Task) bool {
	return t.id == i.TaskID && t.binding == i.Binding && t.parent == i.Parent
}

func (i Intent) targets(t Task) bool {
	return i.boundTo(t) && t.run.Reference == i.Expected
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
	if !intent.targets(before) {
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

// CheckPrepared verifies a proposed task after the journal has checked the
// intent, its binding to the proposal and the absence of pending work.
func (before Task) CheckPrepared(i Intent, prepared Task) error {
	if i.Action == Create {
		initial, err := New(i.TaskID, i.Binding, i.Parent)
		if err != nil {
			return err
		}
		op, err := initial.Prepare(i, i.Admission)
		if err != nil || op.prepared != prepared {
			return domain.ErrInvalid
		}
		return nil
	}
	if i.ExactDispatchID != "" && i.ExactDispatchID != before.run.DispatchID {
		return domain.ErrIdentity
	}
	if !prepared.valid() || !i.boundTo(prepared) || prepared.run != before.run || !i.targets(before) {
		return domain.ErrIdentity
	}
	switch i.Action {
	case Continue, Resume:
		if !before.Allows(i.Action, Capabilities{Continue: true, Resume: true}) {
			return domain.ErrState
		}
		// An unowned follow-up selects no admission. The journal checks its
		// ownership against earlier operations when it validates the image.
		if i.Admission == (AdmissionBinding{}) {
			return nil
		}
		if prepared.admission.State != AdmissionActive {
			return domain.ErrState
		}
	case Message, Cancel:
		if !before.Allows(i.Action, Capabilities{Message: true, Cancel: true}) {
			return domain.ErrState
		}
		if prepared.admission.Binding != before.admission.Binding {
			return domain.ErrIdentity
		}
	case Deliver:
		if !before.run.Lifecycle.Terminal() || !before.run.Reference.Complete(before.binding.Provider) || before.parent.ThreadID == "" || before.run.DispatchID == "" || before.run.DeliveryDispatchID == before.run.DispatchID || prepared.admission != before.admission {
			return domain.ErrState
		}
	default:
		return domain.ErrInvalid
	}
	op, err := before.Prepare(i, i.Admission)
	if err != nil {
		return err
	}
	if op.prepared != prepared {
		return domain.ErrIdentity
	}
	return nil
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
	case Message, Cancel:
		if !r.control(intent) {
			return before, domain.ErrIdentity
		}
		// Cancellation acknowledgement is only requested, never terminal proof.
		next.run.CancelRequested = r.CancelRequested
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
	return t.intent.accepts(lineage, ref)
}

func (intent Intent) accepts(lineage, ref Reference) bool {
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

// CheckNext verifies the caller's task after the receipt has been checked.
func (t Operation) CheckNext(r Receipt, next Task) error {
	expected, err := t.Apply(r)
	if err != nil {
		return err
	}
	// A stored completion also closes a terminal admission when delivery
	// acknowledged a run that had already ended.
	if !expected.valid() || next != expected.closed() {
		return domain.ErrIdentity
	}
	return nil
}
