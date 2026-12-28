package policy

import (
	"context"
	"errors"
	"reflect"
	"testing"

	"github.com/legrch/farol/apps/engine/modules/computer/app/ports/peer"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/authority"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/settings"
	approvalct "github.com/legrch/farol/apps/engine/modules/computer/inbound/peers/approval"
	contract "github.com/legrch/farol/apps/engine/modules/task/inbound/peers/source"
)

// selecting answers as it is told and keeps what it was asked.
type selecting struct {
	facts    *contract.Facts
	approval approvalct.Response
	answer   any
	fails    error
}

func (s *selecting) Carry(_ context.Context, facts *contract.Facts, approval approvalct.Response) (any, error) {
	s.facts, s.approval = facts, approval
	return s.answer, s.fails
}

func TestCarrierGivesTaskTheFactsAndTheProjectedApproval(t *testing.T) {
	task := &selecting{answer: "selection", fails: errors.New("refused")}
	approval := authority.Approval{Generation: 9, Workspaces: []authority.ApprovedWorkspace{{WorkspaceID: "work", Root: "/work", Access: authority.WriteAccess}}}
	measured := &settings.Controls{ExecutableSHA256: "x", MessageLacking: true, Interrupt: &settings.Control{Kind: "k", Protocol: "p", BaseSchemaSHA256: "b", SchemaSHA256: "s"}}
	out, err := Carrier{Task: task}.Carry(t.Context(), &peer.DocumentFacts{Snapshot: []byte("facts"), NowMillis: 7, Controls: measured}, approval)
	want := &contract.Facts{Settings: []byte("facts"), NowMillis: 7, Controls: &contract.Controls{ExecutableSHA256: "x", MessageLacking: true,
		Interrupt: &contract.Control{Kind: "k", Protocol: "p", BaseSchemaSHA256: "b", SchemaSHA256: "s"}}}
	if out != "selection" || err != task.fails || !reflect.DeepEqual(task.facts, want) || !reflect.DeepEqual(task.approval, approvalct.Project(approval)) {
		t.Fatalf("%v %v %+v %+v", out, err, task.facts, task.approval)
	}
	if _, _ = (Carrier{Task: task}).Carry(t.Context(), &peer.DocumentFacts{}, approval); task.facts.Controls != nil {
		t.Fatal("a measurement was invented")
	}
	if _, _ = (Carrier{Task: task}).Carry(t.Context(), nil, approval); task.facts != nil {
		t.Fatal("facts were invented")
	}
}

// What is held is read at every call.
func TestMeasuredReadsTheLastMeasurement(t *testing.T) {
	var last *settings.Controls
	measured := Measured(func() *settings.Controls { return last })
	if measured() != nil {
		t.Fatal("something was invented")
	}
	last = &settings.Controls{ExecutableSHA256: "x", Message: &settings.Control{Kind: "k"}}
	if got := measured(); !reflect.DeepEqual(got, &contract.Controls{ExecutableSHA256: "x", Message: &contract.Control{Kind: "k"}}) {
		t.Fatalf("%+v", got)
	}
}
