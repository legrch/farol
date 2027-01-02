package task

import (
	"testing"

	"github.com/legrch/farol/apps/engine/modules/task/domain"
)

func TestContinuationRequiresSettledRunAndFreshAdmission(t *testing.T) {
	old := AdmissionBinding{"", "owner", "session", "task", 1, "participant", "first"}
	next := old
	next.TaskEpoch++
	next.TurnID = "second"
	current := Task{admission: ExecutionAdmission{
		Binding: old,
		State:   AdmissionClosed,
	}}
	for _, state := range []Lifecycle{Running, Unknown, NeedsInput, Refused, Completed, Failed, Interrupted} {
		current.run.Lifecycle = state
		if current.CanAdvance(next, "") != (state == Completed || state == Failed || state == Interrupted) || current.CanAdvance(next, "pending") || current.CanAdvance(old, "") {
			t.Fatal(state)
		}
	}
	current.admission.State = AdmissionActive
	if current.CanAdvance(next, "") {
		t.Fatal("advanced an active admission")
	}
}

func TestClaudeNeverInventsProviderTurnIdentity(t *testing.T) {
	create := Operation{intent: Intent{
		Action:  Create,
		Binding: Binding{Provider: Claude},
	}}
	invented := Receipt{
		State: Known,
		Reference: Reference{
			SessionID: "session",
			TurnID:    "invented-turn",
		},
	}
	if err := create.CheckReceipt(Reference{}, invented); err != domain.ErrIdentity {
		t.Fatal(err)
	}
}

func TestClaudeCancelNeedsExplicitCapabilityAndSameInvocation(t *testing.T) {
	at := Reference{
		SessionID:    "session",
		InvocationID: "create-1",
	}
	running := Task{
		id:      "task",
		binding: Binding{Provider: Claude},
		run: Run{
			Reference: at,
			Lifecycle: Running,
		},
	}
	if running.Allows(Cancel, Capabilities{
		Create: true,
		Resume: true,
	}) || !running.Allows(Cancel, Capabilities{Cancel: true}) {
		t.Fatal("cancel without its capability")
	}
	cancel := Operation{
		prepared: running,
		intent: Intent{
			Action:   Cancel,
			Binding:  running.binding,
			Expected: at,
		},
	}
	other := at
	other.InvocationID = "another"
	for reference, want := range map[Reference]error{
		at:    nil,
		other: domain.ErrIdentity,
	} {
		next, err := cancel.Apply(Receipt{
			State:           Known,
			Reference:       reference,
			Lifecycle:       Running,
			CancelRequested: true,
		})
		if err != want || next.run.CancelRequested != (want == nil) {
			t.Fatal(reference, next, err)
		}
	}
}

func storedCreate() (Intent, Task) {
	root := Root{"/project", "device", "inode", "/project/.git"}
	b := Binding{
		Provider:     Codex,
		ProfileID:    "profile",
		HostID:       "host",
		ProjectID:    "project",
		WorkspaceID:  "workspace",
		Project:      root,
		Writer:       root,
		ModelAlias:   "alias",
		Model:        "model",
		ConfigDigest: "digest",
	}
	i := Intent{
		Action:      Create,
		TaskID:      "task",
		OperationID: "create",
		Binding:     b,
		Admission:   admissionFixture(),
	}
	return i, Task{
		id:      i.TaskID,
		binding: b,
		admission: ExecutionAdmission{
			Binding: i.Admission,
			State:   AdmissionActive,
		},
		run: Run{Lifecycle: Unknown},
	}
}

func TestCheckPreparedRequiresANewerTurnAfterClosure(t *testing.T) {
	i, before := storedCreate()
	before.run = Run{
		Reference: Reference{
			ThreadID: "thread",
			TurnID:   "first",
		},
		DispatchID: "create",
		Lifecycle:  Completed,
	}
	before.admission.State = AdmissionClosed
	i.Action, i.OperationID, i.Expected = Continue, "follow", before.Reference()
	i.Admission.TaskEpoch, i.Admission.TurnID = 2, "turn-2"
	prepared := before
	prepared.admission = ExecutionAdmission{
		Binding: i.Admission,
		State:   AdmissionActive,
	}
	if err := before.CheckPrepared(i, prepared); err != nil {
		t.Fatal(err)
	}
	i.Admission.TaskEpoch = 1
	prepared.admission.Binding = i.Admission
	if err := before.CheckPrepared(i, prepared); err != domain.ErrState {
		t.Fatal("non-advancing epoch accepted", err)
	}
}

func TestCheckPreparedRefusesDriftAndUnknownActions(t *testing.T) {
	i, before := storedCreate()
	before.run = Run{
		Reference: Reference{
			ThreadID: "thread",
			TurnID:   "first",
		},
		DispatchID: "create",
		Lifecycle:  Completed,
	}
	before.admission.State = AdmissionClosed
	i.Action, i.Expected = "bogus", before.Reference()
	if err := before.CheckPrepared(i, before); err != domain.ErrInvalid {
		t.Fatal(err)
	}
	i.Action = Message
	drift := before
	drift.binding.Model = "other"
	if err := before.CheckPrepared(i, drift); err != domain.ErrIdentity {
		t.Fatal(err)
	}
	i.ExactDispatchID = "foreign"
	if err := before.CheckPrepared(i, before); err != domain.ErrIdentity {
		t.Fatal(err)
	}
}

func TestCheckNextRequiresTheTaskDerivedFromTheReceipt(t *testing.T) {
	i, before := storedCreate()
	op := Pending(before, i)
	next := before
	next.run.Lifecycle, next.admission.State = Refused, AdmissionClosed
	if err := op.CheckNext(Receipt{
		State: Rejected,
		Code:  "refusal",
	}, next); err != nil {
		t.Fatal(err)
	}
	ref := Reference{
		ThreadID: "thread",
		TurnID:   "create",
	}
	known := before
	known.run = Run{
		Reference:  ref,
		Lifecycle:  Running,
		DispatchID: "create",
	}
	receipt := Receipt{
		State:     Known,
		Reference: ref,
		Lifecycle: Running,
	}
	if err := op.CheckNext(receipt, known); err != nil {
		t.Fatal(err)
	}
	known.run.Result = "forged"
	if err := op.CheckNext(receipt, known); err != domain.ErrIdentity {
		t.Fatal(err)
	}
	i.Action = "bogus"
	if err := Pending(before, i).CheckNext(receipt, before); err != domain.ErrInvalid {
		t.Fatal(err)
	}
}
