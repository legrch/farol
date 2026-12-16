package connector

import (
	"context"
	"encoding/json"
	"testing"

	wire "github.com/legrch/farol/gen/desktop/v1"
	processsvc "github.com/legrch/farol/modules/computer/app/services/process"
	"github.com/legrch/farol/transport/desktop"
)

// Each refusal reuses the valid body and connector that the live audit
// accepts, and changes only the effect ID or the backend lifetime.
func TestAuditMethodReportsOnlyObservedPublications(t *testing.T) {
	connector := func() *processsvc.Connector {
		return processsvc.NewConnector(processsvc.ConnectorDependencies{Valid: desktop.ValidID})
	}
	method := AuditMethod(context.Background(), connector)
	invalid, _ := desktop.InvalidRequest()
	body, _ := json.Marshal(wire.ComputerProcessAuditRequest{OperationId: "operation", BuildId: "build", RuntimeId: "runtime"})
	out, err := method.Handle(context.Background(), desktop.Request{Body: body})
	if err != nil || out.Status != "ok" {
		t.Fatal("audit", out, err)
	}
	var result wire.ComputerProcessAuditResult
	if json.Unmarshal(out.Data, &result) != nil || result.State != "not_observed" || result.Fact != nil {
		t.Fatal("an unobserved operation disclosed a fact", string(out.Data))
	}
	if out, err := method.Handle(context.Background(), desktop.Request{OperationID: "effect", Body: body}); err != nil || out.Code != invalid.Code {
		t.Fatal("an effect ID reached the read-only audit", out, err)
	}
	ended, cancel := context.WithCancel(context.Background())
	cancel()
	if out, err := AuditMethod(ended, connector).Handle(context.Background(), desktop.Request{Body: body}); err != nil || out.Code != invalid.Code {
		t.Fatal("audit after the backend lifetime", out, err)
	}
}

func TestAuditExcerptOmitsEmptyFields(t *testing.T) {
	got := auditExcerptWire(processsvc.AuditExcerpt{State: "available", Text: "x"})
	if got.State != "available" || got.Reason != nil || got.Text == nil || *got.Text != "x" {
		t.Fatal("excerpt", got)
	}
}
