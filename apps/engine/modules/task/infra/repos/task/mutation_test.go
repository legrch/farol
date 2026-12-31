package task

import (
	"errors"
	"testing"

	"github.com/legrch/farol/apps/engine/modules/task/domain"
	"github.com/legrch/farol/apps/engine/modules/task/domain/task"
)

func mutationTerminal() task.Task {
	_, t := filesystemCreate(task.Codex)
	t.Reference = filesystemReference(task.Codex, "create")
	t.Lifecycle, t.DispatchID = task.Completed, "create"
	t.Admission.State = task.AdmissionClosed
	return t
}

func TestFilesystemPrepareContinueNeedsNewerClosedAdmission(t *testing.T) {
	before := mutationTerminal()
	i, _ := filesystemCreate(task.Codex)
	i.Action, i.OperationID, i.Expected = task.Continue, "follow", before.Reference
	i.Admission.TaskEpoch, i.Admission.TurnID = 2, "turn-2"
	prepared := before
	prepared.Admission = task.ExecutionAdmission{Binding: i.Admission, State: task.AdmissionActive}
	if err := filesystemPrepare(&filesystemImage{}, before, prepared, i); err != nil {
		t.Fatal(err)
	}
	stale := i
	stale.Admission.TaskEpoch = 1
	prepared.Admission.Binding = stale.Admission
	if err := filesystemPrepare(&filesystemImage{}, before, prepared, stale); !errors.Is(err, domain.ErrState) {
		t.Fatal("non-advancing epoch accepted", err)
	}
}

func TestFilesystemPrepareRefusesDriftedBindingAndUnknownAction(t *testing.T) {
	before := mutationTerminal()
	i, _ := filesystemCreate(task.Codex)
	i.Action = task.Action("bogus")
	if err := filesystemPrepare(&filesystemImage{}, before, before, i); err == nil {
		t.Fatal("bogus action accepted")
	}
	i.Action, i.Expected = task.Message, before.Reference
	drift := before
	drift.Binding.Model = "other"
	if err := filesystemPrepare(&filesystemImage{}, before, drift, i); !errors.Is(err, domain.ErrIdentity) {
		t.Fatal(err)
	}
	i.ExactDispatchID = "foreign"
	if err := filesystemPrepare(&filesystemImage{}, before, before, i); !errors.Is(err, domain.ErrIdentity) {
		t.Fatal(err)
	}
}

func TestFilesystemFinishRejectedCreateRefusesAndKnownMustMatchReceipt(t *testing.T) {
	i, before := filesystemCreate(task.Codex)
	next := before
	next.Lifecycle = task.Refused
	next.Admission.State = task.AdmissionClosed
	if err := filesystemFinish(before, i, task.Receipt{State: task.Rejected}, next); err != nil {
		t.Fatal(err)
	}
	ref := filesystemReference(task.Codex, "create")
	known := before
	known.Reference, known.Lifecycle, known.DispatchID = ref, task.Running, "create"
	if err := filesystemFinish(before, i, task.Receipt{State: task.Known, Reference: ref, Lifecycle: task.Running}, known); err != nil {
		t.Fatal(err)
	}
	known.Result = "forged"
	if err := filesystemFinish(before, i, task.Receipt{State: task.Known, Reference: ref, Lifecycle: task.Running}, known); !errors.Is(err, domain.ErrIdentity) {
		t.Fatal(err)
	}
	i.Action = task.Action("bogus")
	if err := filesystemFinish(before, i, task.Receipt{State: task.Known}, before); !errors.Is(err, domain.ErrInvalid) {
		t.Fatal(err)
	}
}
