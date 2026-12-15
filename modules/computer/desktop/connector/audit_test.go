package connector

import (
	"context"
	"encoding/json"
	"testing"

	wire "github.com/legrch/farol/gen/desktop/v1"
	processsvc "github.com/legrch/farol/modules/computer/app/services/process"
	"github.com/legrch/farol/transport/desktop"
)

func TestAuditMethodReportsOnlyObservedPublications(t *testing.T) {
	method := AuditMethod(context.Background(), func() *processsvc.Connector {
		return processsvc.NewConnector(processsvc.ConnectorDependencies{Valid: desktop.ValidID})
	})
	invalid, _ := desktop.InvalidRequest()
	if out, err := method.Handle(context.Background(), desktop.Request{OperationID: "effect", Body: []byte("{}")}); err != nil || out.Code != invalid.Code {
		t.Fatal("an effect ID reached the read-only audit", out, err)
	}
	body, _ := json.Marshal(wire.ComputerProcessAuditRequest{OperationId: "operation", BuildId: "build", RuntimeId: "runtime"})
	out, err := method.Handle(context.Background(), desktop.Request{Body: body})
	if err != nil || out.Status != "ok" {
		t.Fatal("audit", out, err)
	}
	var result wire.ComputerProcessAuditResult
	if json.Unmarshal(out.Data, &result) != nil || result.State != "not_observed" || result.Fact != nil {
		t.Fatal("an unobserved operation disclosed a fact", string(out.Data))
	}
	ended, cancel := context.WithCancel(context.Background())
	cancel()
	if out, _ := AuditMethod(ended, nil).Handle(context.Background(), desktop.Request{Body: body}); out.Code != invalid.Code {
		t.Fatal("audit after the backend lifetime")
	}
}

func TestAuditExcerptOmitsEmptyFields(t *testing.T) {
	got := auditExcerptWire(processsvc.AuditExcerpt{State: "available", Text: "x"})
	if got.State != "available" || got.Reason != nil || got.Text == nil || *got.Text != "x" {
		t.Fatal("excerpt", got)
	}
}
