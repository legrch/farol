package process

import (
	"context"
	"testing"
)

func TestDetailsAreUnavailableWithoutAWorker(t *testing.T) {
	h := newConnectorHarness(t)
	scope := connectorScopeDouble()
	result := TerminalResult{Scope: scope, Intent: Intent{OperationID: "operation"}}
	p := Fixture{Origin: scope, Result: &result, Publication: "digest"}.Attempt()
	h.stage("operation", p, true)
	h.d.Slots = make(chan struct{})
	query := AuditQuery{OperationID: "operation", BuildID: scope.Host.BuildID, RuntimeID: scope.Host.RuntimeID}
	if out, err := NewConnector(h.d).Details(context.Background(), query); err != nil || out.Available || !p.auditFinal || !p.auditStarted {
		t.Fatal("details without a worker", out, err)
	}
}
