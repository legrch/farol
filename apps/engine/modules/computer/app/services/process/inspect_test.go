package process

import (
	"context"
	"testing"

	"github.com/legrch/farol/apps/engine/modules/computer/app/ports/repo"
)

// Each case starts from an acknowledged original whose audit and details
// disclose, then changes only its acknowledgement or one reference field.
func TestAuditDisclosesOnlyAnAcknowledgedOriginal(t *testing.T) {
	for name, change := range map[string]func(h *connectorHarness, p *Attempt, q *AuditQuery){
		"unacknowledged": func(_ *connectorHarness, p *Attempt, _ *AuditQuery) { Edit(p, func(f *Fixture) { f.Publication = "" }) },
		"foreign-origin": func(_ *connectorHarness, p *Attempt, _ *AuditQuery) {
			Edit(p, func(f *Fixture) { f.Origin.Host.BuildID = "foreign" })
		},
		// The same acknowledged attempt held under another operation ID.
		"foreign-operation": func(h *connectorHarness, p *Attempt, q *AuditQuery) {
			h.l.records["other"] = &recordDouble{attempt: p, settled: true}
			q.OperationID = "other"
		},
		"foreign-build":   func(_ *connectorHarness, _ *Attempt, q *AuditQuery) { q.BuildID = "foreign" },
		"foreign-runtime": func(_ *connectorHarness, _ *Attempt, q *AuditQuery) { q.RuntimeID = "foreign" },
	} {
		t.Run(name, func(t *testing.T) {
			h, p, _, capture := capturedFixture(t)
			if _, err := h.c.Retain(context.Background(), RetainCommand{OperationID: "operation", Attempt: p, Capture: capture}); err != nil {
				t.Fatal(err)
			}
			// Not p.result, which the release of the output replaces meanwhile.
			scope := p.origin
			query := AuditQuery{OperationID: "operation", BuildID: scope.Host.BuildID, RuntimeID: scope.Host.RuntimeID}
			if out, err := h.c.Audit(query); err != nil || !out.Observed || out.Audit.OperationID != "operation" {
				t.Fatal("acknowledged original was not audited", out, err)
			}
			if out, err := h.c.Details(context.Background(), query); err != nil || !out.Available {
				t.Fatal("acknowledged original had no details", out, err)
			}
			h.l.With(func(repo.LedgerHeld[*Attempt]) { change(h, p, &query) })
			if out, err := h.c.Audit(query); err != nil || out.Observed {
				t.Fatal("audit disclosed", out)
			}
			if out, err := h.c.Details(context.Background(), query); err != nil || out.Available {
				t.Fatal("details disclosed", out)
			}
		})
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
