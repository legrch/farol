package task

import (
	"github.com/legrch/farol/apps/engine/modules/task/domain"
)

type Lifecycle string

const (
	Unknown     Lifecycle = "outcome_unknown"
	Running     Lifecycle = "running"
	Completed   Lifecycle = "completed"
	Failed      Lifecycle = "failed"
	Interrupted Lifecycle = "interrupted"
	NeedsInput  Lifecycle = "needs_input"
	Refused     Lifecycle = "refused"
)

func (l Lifecycle) Terminal() bool {
	return l == Completed || l == Failed || l == Interrupted || l == NeedsInput
}

func (l Lifecycle) Valid() bool {
	return l == Unknown || l == Running || l == Refused || l.Terminal()
}

// Run belongs to its enclosing Task. DispatchID is the launch operation ID.
// The journal embeds the current run inline and retains earlier launch receipts.
type Run struct {
	Reference          Reference
	Lifecycle          Lifecycle
	Result             string
	DispatchID         string
	CancelRequested    bool
	DeliveryDispatchID string
}

func (t Run) CanContinue() bool {
	return t.Lifecycle == Completed || t.Lifecycle == Failed || t.Lifecycle == Interrupted
}

func (t Task) Observe(ref Reference, state Lifecycle, result string) (Task, error) {
	if t.run.Lifecycle != Running || ref != t.run.Reference || !state.observed(result) {
		return t, domain.ErrIdentity
	}
	t.run.Lifecycle, t.run.Result = state, result
	return t.closed(), nil
}

// ReusesLaunch reports whether another known launch of this task owns ref.
// Controls and delivery refer to an existing run without launching one.
func (i Intent) ReusesLaunch(ref Reference, other Intent, receipt Receipt) bool {
	if i.TaskID != other.TaskID || i.OperationID == other.OperationID || receipt.State != Known || receipt.Reference != ref {
		return false
	}
	return i.launches() && other.launches() && ref.Complete(i.Binding.Provider)
}

func (i Intent) launches() bool {
	return i.Action == Create || i.Action == Continue || i.Action == Resume
}

// Launch gives a known launch its own identity and evidence. A task keeps its
// last run until its successor has a known provider reference.
func (intent Intent) Launch(r Receipt) (Run, error) {
	if !ID(intent.OperationID) || r.State != Known || !r.Reference.Complete(intent.Binding.Provider) {
		return Run{}, domain.ErrIdentity
	}
	if !intent.launches() {
		return Run{}, domain.ErrInvalid
	}
	if intent.Binding.Provider == Claude && r.Reference.InvocationID != intent.OperationID {
		return Run{}, domain.ErrIdentity
	}
	if !r.Lifecycle.observed(r.Result) {
		return Run{}, domain.ErrInvalid
	}
	if intent.Action != Create && (!intent.Expected.SameSession(r.Reference, intent.Binding.Provider) || intent.Expected == r.Reference) {
		return Run{}, domain.ErrIdentity
	}

	return Run{
		Reference:  r.Reference,
		Lifecycle:  r.Lifecycle,
		Result:     r.Result,
		DispatchID: intent.OperationID,
	}, nil
}

func (l Lifecycle) observed(result string) bool {
	return l.Valid() && l != Unknown && l != Refused && validResult(result)
}

// CheckObservation verifies the whole task against the reported run.
func (t Task) CheckObservation(next Task) error {
	if t.run.Lifecycle != Running {
		return domain.ErrState
	}
	if !next.run.Lifecycle.observed(next.run.Result) {
		return domain.ErrInvalid
	}
	expected, err := t.Observe(next.run.Reference, next.run.Lifecycle, next.run.Result)
	if err != nil {
		return err
	}
	if next != expected {
		return domain.ErrIdentity
	}
	return nil
}
