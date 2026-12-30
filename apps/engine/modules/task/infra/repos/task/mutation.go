package task

import (
	"github.com/legrch/farol/apps/engine/modules/task/app/ports/repo"
	"github.com/legrch/farol/apps/engine/modules/task/domain/task"
)

func filesystemPrepare(image *filesystemImage, before, prepared task.Task, i task.Intent) error {
	if i.ExactDispatchID != "" && i.ExactDispatchID != before.DispatchID {
		return task.ErrIdentity
	}
	expected := before
	expected.Admission = prepared.Admission
	if prepared != expected || i.Binding != before.Binding || i.Parent != before.Parent || i.Expected != before.Reference || !filesystemAdmission(prepared.Admission, before.ID) {
		return task.ErrIdentity
	}
	owned := i.Admission != (task.AdmissionBinding{})
	switch i.Action {
	case task.Continue, task.Resume:
		if !before.Allows(i.Action, task.Capabilities{Continue: true, Resume: true}) {
			return task.ErrState
		}
		if owned && (prepared.Admission.State != task.AdmissionActive || !before.CanAdvance(i.Admission, image.Tasks[i.TaskID].Pending)) {
			return task.ErrState
		}
	case task.Message, task.Cancel:
		if !before.Allows(i.Action, task.Capabilities{Message: true, Cancel: true}) {
			return task.ErrState
		}
		if prepared.Admission.Binding != before.Admission.Binding {
			return task.ErrIdentity
		}
		if owned {
			state := before.Admission.State
			if i.Action == task.Cancel {
				state = task.AdmissionRevoked
			} else if state != task.AdmissionActive {
				return task.ErrState
			}
			if prepared.Admission.State != state {
				return task.ErrIdentity
			}
		}
	case task.Deliver:
		if !before.Lifecycle.Terminal() || !before.Reference.Complete(before.Binding.Provider) || before.Parent.ThreadID == "" || before.DispatchID == "" || before.DeliveryDispatchID == before.DispatchID || prepared.Admission != before.Admission {
			return task.ErrState
		}
		for _, op := range image.Operations {
			if op.Intent.TaskID == i.TaskID && op.Intent.Action == task.Deliver && op.Intent.Expected == i.Expected {
				return task.ErrState
			}
		}
	default:
		return task.ErrInvalid
	}
	return nil
}
func filesystemFinish(before task.Task, i task.Intent, r task.Receipt, next task.Task) error {
	expected := before
	if r.State == task.Rejected {
		if i.Action == task.Create {
			expected.Lifecycle = task.Refused
		}
		if i.Action == task.Deliver {
			expected.DeliveryDispatchID = before.DispatchID
		}
	} else {
		switch i.Action {
		case task.Create, task.Continue, task.Resume:
			run, err := i.Launch(r)
			if err != nil {
				return err
			}
			expected.Run = run
		case task.Message:
		case task.Cancel:
			expected.CancelRequested = true
		case task.Deliver:
			expected.DeliveryDispatchID = before.DispatchID
		default:
			return task.ErrInvalid
		}
	}
	if expected.Admission.Binding != (task.AdmissionBinding{}) && expected.Admission.State != task.AdmissionRevoked && (expected.Lifecycle.Terminal() || expected.Lifecycle == task.Refused) {
		expected.Admission.State = task.AdmissionClosed
	}
	if next != expected {
		return task.ErrIdentity
	}
	return nil
}

func (image *filesystemImage) reusesLaunch(i task.Intent, ref task.Reference) bool {
	for _, op := range image.Operations {
		if op.Settled && i.ReusesLaunch(ref, op.Intent, op.Receipt) {
			return true
		}
	}
	return false
}

// filesystemSettle ends a pending operation with its receipt and leaves the task
// as next. The revision is the caller's to raise, once for its whole update.
func filesystemSettle(image *filesystemImage, id string, receipt task.Receipt, next task.Task) error {
	op, snapshot, err := filesystemPending(image, id)
	if err != nil {
		return err
	}
	if receipt.State == task.Uncertain || (receipt.State == task.Rejected && !receipt.RefusesAfter(op.Intent.Action, op.Lineage)) {
		return task.ErrUnknown
	}
	if receipt.State == task.Rejected {
		// The empty thread goes: a stored refusal has no lineage, and an engine
		// of before takes a journal with one for a damaged one.
		op.Lineage = task.Reference{}
	}
	if !filesystemReceipt(op.Intent, op.Lineage, receipt) || (receipt.State == task.Known && image.reusesLaunch(op.Intent, receipt.Reference)) {
		return task.ErrIdentity
	}
	if err := filesystemFinish(snapshot.Task, op.Intent, receipt, next); err != nil {
		return err
	}
	op.Receipt, op.Settled = receipt, true
	snapshot.Task, snapshot.Pending = next, ""
	image.Operations[id], image.Tasks[next.ID] = op, snapshot
	return nil
}

// filesystemReplace gives up on the pending message or stop of a task for a stop
// that takes its place. One that the provider acknowledged is known, not given up.
func filesystemReplace(image *filesystemImage, before repo.Snapshot, id string) error {
	if before.Pending != id {
		return task.ErrConflict
	}
	if action := image.Operations[id].Intent.Action; action != task.Message && action != task.Cancel {
		return task.ErrUnknown
	}
	return filesystemSettle(image, id, task.Receipt{State: task.Rejected, Code: task.NeverKnown}, before.Task)
}
