package process

import (
	"context"
	"testing"

	processdomain "github.com/legrch/farol/apps/engine/modules/computer/domain/process"
)

func TestDetailsAreUnavailableWithoutAWorker(t *testing.T) {
	h := newConnectorHarness(t)
	scope := connectorScopeDouble()
	result := processdomain.Completion{Scope: scope, Intent: processdomain.Intent{OperationID: "operation"}}
	p := staged{Origin: scope, Result: &result, Publication: "digest"}.Attempt()
	h.stage("operation", p, true)
	h.d.Slots = make(chan struct{})
	query := AuditQuery{OperationID: "operation", BuildID: scope.Host.BuildID, RuntimeID: scope.Host.RuntimeID}
	if out, err := New(h.d).Details(context.Background(), DetailsQuery(query)); err != nil || out.Available || !p.auditFinal || !p.auditStarted {
		t.Fatal("details without a worker", out, err)
	}
}
