package task

import (
	"testing"

	"github.com/legrch/farol/apps/engine/modules/task/domain"
)

func TestSettlementPreservesUnknownEffectsAndClearsAnUnusedThread(t *testing.T) {
	i, _ := storedCreate()
	thread := Reference{ThreadID: "thread"}
	turn := Reference{
		ThreadID: "thread",
		TurnID:   "turn",
	}
	for _, c := range []struct {
		at      Reference
		receipt Receipt
		want    error
	}{
		{thread, Receipt{
			State: Rejected,
			Code:  NotSent,
		}, nil},
		{thread, Receipt{
			State: Rejected,
			Code:  "refusal",
		}, domain.ErrUnknown},
		{turn, Receipt{
			State: Rejected,
			Code:  NotSent,
		}, domain.ErrUnknown},
		{Reference{}, Receipt{State: Uncertain}, domain.ErrUnknown},
		{Reference{}, Receipt{State: Rejected}, domain.ErrIdentity},
	} {
		lineage, err := c.receipt.Settlement(i, c.at)
		if err != c.want || err == nil && lineage != (Reference{}) {
			t.Fatal(c, lineage, err)
		}
	}
}

func TestDeliveryAcknowledgesTheExpectedTurnWithoutProgress(t *testing.T) {
	i, before := storedCreate()
	i.Action = Deliver
	i.Expected = Reference{
		ThreadID: "thread",
		TurnID:   "turn",
	}
	r := Receipt{
		State:     Known,
		Reference: i.Expected,
	}
	if Pending(before, i).Accepts(Reference{}, i.Expected) || !r.ValidFor(i, Reference{}) {
		t.Fatal("delivery must acknowledge the turn without recording progress")
	}
	r.Result = "another result"
	if r.ValidFor(i, Reference{}) {
		t.Fatal("accepted a result on delivery")
	}
}

func TestTurnOwnsThePreparedRecord(t *testing.T) {
	root := Root{"/project", "device", "inode", "/project/.git"}
	b := Binding{
		Provider:     Claude,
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
	initial, err := New("task", b, Parent{})
	if err != nil {
		t.Fatal(err)
	}
	intent := Intent{
		Action:      Create,
		TaskID:      "task",
		OperationID: "launch",
		Binding:     b,
	}
	turn, err := initial.Prepare(intent, AdmissionBinding{})
	if err != nil {
		t.Fatal(err)
	}
	record, copyIntent := turn.Prepared()
	record.run.CancelRequested = true
	copyIntent.OperationID = "foreign"
	if _, err = record.Prepare(intent, AdmissionBinding{}); err != domain.ErrInvalid {
		t.Fatal("accepted cancellation before dispatch", err)
	}
	receipt := Receipt{
		State:     Known,
		Lifecycle: Running,
		Reference: Reference{
			SessionID:    "session",
			InvocationID: copyIntent.OperationID,
		},
	}
	if next, err := turn.Apply(receipt); err != domain.ErrIdentity || next != initial {
		t.Fatal("accepted another invocation", next, err)
	}
	if err := turn.CheckReceipt(Reference{SessionID: "other"}, receipt); err != domain.ErrIdentity {
		t.Fatal("crossed progress", err)
	}
	if err := turn.CheckReceipt(receipt.Reference, Receipt{State: Rejected}); err != domain.ErrIdentity {
		t.Fatal("refusal erased progress", err)
	}
	receipt.Reference.InvocationID = "launch"
	running, err := turn.Apply(receipt)
	if err != nil || running.run.CancelRequested || running.run.DispatchID != "launch" {
		t.Fatal(running, err)
	}
	if running.run.Lifecycle != Running || initial.run.Lifecycle == Running {
		t.Fatal("incorrect polling eligibility")
	}
	stop, err := running.Prepare(Intent{
		Action:      Cancel,
		TaskID:      "task",
		OperationID: "stop",
		Binding:     b,
		Expected:    running.run.Reference,
	}, AdmissionBinding{})
	if err != nil {
		t.Fatal(err)
	}
	receipt.CancelRequested = true
	stopped, err := stop.Apply(receipt)
	if err != nil || !stopped.run.CancelRequested || stopped.run.Lifecycle != Running {
		t.Fatal(stopped, err)
	}
	if next, err := stop.Apply(Receipt{State: Uncertain}); err == nil || next != running {
		t.Fatal("settled unknown stop", next, err)
	}
}
