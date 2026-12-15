package process

import (
	"context"
	"testing"
)

func TestAuditDisclosesOnlyAnAcknowledgedOriginal(t *testing.T) {
	h := newConnectorHarness(t)
	scope := connectorScopeDouble()
	result := TerminalResult{Scope: scope, Intent: Intent{OperationID: "operation"}}
	p := Fixture{Origin: scope, Result: &result}.Attempt()
	h.stage("operation", p, true)
	query := AuditQuery{OperationID: "operation", BuildID: scope.Host.BuildID, RuntimeID: scope.Host.RuntimeID}
	if out, err := h.c.Audit(query); err != nil || out.Observed {
		t.Fatal("unacknowledged result disclosed")
	}
	Edit(p, func(f *Fixture) { f.Publication = "digest" })
	for _, q := range []AuditQuery{{OperationID: "operation", BuildID: "foreign", RuntimeID: scope.Host.RuntimeID}, {OperationID: "operation", BuildID: scope.Host.BuildID, RuntimeID: "foreign"}, {OperationID: "other", BuildID: scope.Host.BuildID, RuntimeID: scope.Host.RuntimeID}} {
		if out, _ := h.c.Audit(q); out.Observed {
			t.Fatal("foreign reference disclosed", q)
		}
		if out, _ := h.c.Details(context.Background(), q); out.Available {
			t.Fatal("foreign details disclosed", q)
		}
	}
}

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

func TestProjectWithoutAFilterIsUnavailable(t *testing.T) {
	h := newConnectorHarness(t)
	out, err := h.c.Project(context.Background(), ProjectQuery{Command: "git status"})
	if err != nil || out.Command != ProjectAuditCommand("git status", nil) {
		t.Fatal("projection without a filter", out, err)
	}
}
