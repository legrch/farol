package command

import (
	"context"
	"testing"

	"github.com/legrch/farol/apps/engine/modules/computer/domain/process"
	"github.com/legrch/farol/tests/support/commandfixture"
)

func TestDetailsAreUnavailableWithoutAWorker(t *testing.T) {
	h := newHarness(t)
	scope := commandfixture.Scope()
	result := process.Completion{
		Scope:  scope,
		Intent: process.Intent{OperationID: "operation"},
	}
	p := staged{
		Origin:      scope,
		Result:      &result,
		Publication: "digest",
	}.Attempt()
	h.stage("operation", p, true)
	h.d.Slots = make(chan struct{})
	query := auditQuery{
		OperationID: "operation",
		BuildID:     scope.Host.BuildID,
		RuntimeID:   scope.Host.RuntimeID,
	}
	if details, available := h.call().details(context.Background(), query); available || !p.auditFinal || !p.auditStarted {
		t.Fatal("details without a worker", details)
	}
}
