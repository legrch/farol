package publication

import (
	"context"
	"errors"
	"reflect"
	"testing"

	peerport "github.com/legrch/farol/apps/engine/modules/computer/app/ports/peer"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/authority"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/settings"
	approvalpeer "github.com/legrch/farol/apps/engine/modules/computer/inbound/peers/approval"
	sourcepeer "github.com/legrch/farol/apps/engine/modules/task/inbound/peers/source"
)

// selecting answers as it is told and keeps what it was asked.
type selecting struct {
	facts    *sourcepeer.Facts
	approval approvalpeer.Response
	answer   any
	fails    error
}

func (s *selecting) Carry(_ context.Context, facts *sourcepeer.Facts, decision approvalpeer.Response) (any, error) {
	s.facts, s.approval = facts, decision
	return s.answer, s.fails
}

func TestCarrierGivesTaskTheFactsAndTheProjectedApproval(t *testing.T) {
	task := &selecting{
		answer: "selection",
		fails:  errors.New("refused"),
	}
	decision := authority.Approval{
		Generation: 9,
		Workspaces: []authority.ApprovedWorkspace{{
			WorkspaceID: "work",
			Root:        "/work",
			Access:      authority.WriteAccess,
		}},
	}
	measured := &settings.Controls{
		ExecutableSHA256: "x",
		MessageLacking:   true,
		Interrupt: &settings.Control{
			Kind:             "k",
			Protocol:         "p",
			BaseSchemaSHA256: "b",
			SchemaSHA256:     "s",
		},
	}
	out, err := Client{task: task}.Carry(t.Context(), peerport.CarryParams{
		Facts: &peerport.DocumentFacts{
			Snapshot:  []byte("facts"),
			NowMillis: 7,
			Controls:  measured,
		},
		Approval: decision,
	})
	want := &sourcepeer.Facts{
		Settings:  []byte("facts"),
		NowMillis: 7,
		Controls: &sourcepeer.Controls{
			ExecutableSHA256: "x",
			MessageLacking:   true,
			Interrupt: &sourcepeer.Control{
				Kind:             "k",
				Protocol:         "p",
				BaseSchemaSHA256: "b",
				SchemaSHA256:     "s",
			},
		},
	}
	if out != "selection" || err != task.fails || !reflect.DeepEqual(task.facts, want) || !reflect.DeepEqual(task.approval, approvalpeer.Project(decision)) {
		t.Fatalf("%v %v %+v %+v", out, err, task.facts, task.approval)
	}
	if _, _ = (Client{task: task}).Carry(t.Context(), peerport.CarryParams{
		Facts:    &peerport.DocumentFacts{},
		Approval: decision,
	}); task.facts.Controls != nil {
		t.Fatal("a measurement was invented")
	}
	if _, _ = (Client{task: task}).Carry(t.Context(), peerport.CarryParams{
		Facts:    nil,
		Approval: decision,
	}); task.facts != nil {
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
	last = &settings.Controls{
		ExecutableSHA256: "x",
		Message:          &settings.Control{Kind: "k"},
	}
	if got := measured(); !reflect.DeepEqual(got, &sourcepeer.Controls{
		ExecutableSHA256: "x",
		Message:          &sourcepeer.Control{Kind: "k"},
	}) {
		t.Fatalf("%+v", got)
	}
}
