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
		"unacknowledged": func(_ *connectorHarness, p *Attempt, _ *AuditQuery) {
			editAttempt(p, func(f *staged) { f.Publication = "" })
		},
		"foreign-origin": func(_ *connectorHarness, p *Attempt, _ *AuditQuery) {
			editAttempt(p, func(f *staged) { f.Origin.Host.BuildID = "foreign" })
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
			h, p, _ := capturedFixture(t)
			if err := p.retain(context.Background(), h.c, "operation"); err != nil {
				t.Fatal(err)
			}
			// Not p.execution.Result, which the release of the output replaces meanwhile.
			scope := p.execution.Origin
			query := AuditQuery{OperationID: "operation", BuildID: scope.Host.BuildID, RuntimeID: scope.Host.RuntimeID}
			if out, err := h.c.Audit(context.Background(), query); err != nil || !out.Observed || out.Audit.OperationID != "operation" {
				t.Fatal("acknowledged original was not audited", out, err)
			}
			if out, err := h.c.Details(context.Background(), DetailsQuery(query)); err != nil || !out.Available {
				t.Fatal("acknowledged original had no details", out, err)
			}
			h.l.With(func(repo.LedgerHeld[*Attempt]) { change(h, p, &query) })
			if out, err := h.c.Audit(context.Background(), query); err != nil || out.Observed {
				t.Fatal("audit disclosed", out)
			}
			if out, err := h.c.Details(context.Background(), DetailsQuery(query)); err != nil || out.Available {
				t.Fatal("details disclosed", out)
			}
		})
	}
}
