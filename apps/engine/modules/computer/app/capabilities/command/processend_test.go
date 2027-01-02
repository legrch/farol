package command

import (
	"context"
	"testing"

	repoport "github.com/legrch/farol/apps/engine/modules/computer/app/ports/repo"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/audit"
	"github.com/legrch/farol/tests/support/commandfixture"
)

// Each case starts from an acknowledged original whose audit and details
// disclose, then changes only its acknowledgement or one reference field.
func TestAuditDisclosesOnlyAnAcknowledgedOriginal(t *testing.T) {
	for name, change := range map[string]func(h *harness, p *Attempt, q *auditQuery){
		"unacknowledged": func(_ *harness, p *Attempt, _ *auditQuery) {
			editAttempt(p, func(f *staged) { f.Publication = "" })
		},
		"foreign-origin": func(_ *harness, p *Attempt, _ *auditQuery) {
			editAttempt(p, func(f *staged) { f.Origin.Host.BuildID = "foreign" })
		},
		// The same acknowledged attempt held under another operation ID.
		"foreign-operation": func(h *harness, p *Attempt, q *auditQuery) {
			h.l.Records["other"] = &commandfixture.Record[*Attempt]{
				Attempt: p,
				Settled: true,
			}
			q.OperationID = "other"
		},
		"foreign-build":   func(_ *harness, _ *Attempt, q *auditQuery) { q.BuildID = "foreign" },
		"foreign-runtime": func(_ *harness, _ *Attempt, q *auditQuery) { q.RuntimeID = "foreign" },
	} {
		t.Run(name, func(t *testing.T) {
			h, p, _ := capturedFixture(t)
			if err := p.retain(context.Background(), h.c, "operation"); err != nil {
				t.Fatal(err)
			}
			// Not p.execution.Result, which the release of the output replaces meanwhile.
			scope := p.execution.Origin
			query := auditQuery{
				OperationID: "operation",
				BuildID:     scope.Host.BuildID,
				RuntimeID:   scope.Host.RuntimeID,
			}
			if end, observed := h.c.audit(query); !observed || end.OperationID != "operation" {
				t.Fatal("acknowledged original was not audited", end)
			}
			if details, available := h.c.details(context.Background(), query); !available {
				t.Fatal("acknowledged original had no details", details)
			}
			h.l.With(func(repoport.LedgerHeld[*Attempt]) { change(h, p, &query) })
			if end, observed := h.c.audit(query); observed {
				t.Fatal("audit disclosed", end)
			}
			if details, available := h.c.details(context.Background(), query); available {
				t.Fatal("details disclosed", details)
			}
		})
	}
}

func TestProcessEndIsReadOnlyInItsLifetimeAndWhereItWasObserved(t *testing.T) {
	h, p, _ := capturedFixture(t)
	if err := p.retain(context.Background(), h.c, "operation"); err != nil {
		t.Fatal(err)
	}
	root := rootOver(h, &rootRecords{view: h.l})
	host := h.inspect(p).Result.Scope.Host
	reference := audit.Reference{
		OperationID: "operation",
		BuildID:     host.BuildID,
		RuntimeID:   host.RuntimeID,
	}
	if fact, observed := root.ProcessEnd(context.Background(), reference); !observed || fact.OperationID != "operation" || fact.BuildID != host.BuildID || fact.RuntimeID != host.RuntimeID || fact.Details == nil || fact.Damaged {
		t.Fatal("the end", fact, observed)
	}
	reference.OperationID = "other"
	if _, observed := root.ProcessEnd(context.Background(), reference); observed {
		t.Fatal("an end nobody observed")
	}
	reference.OperationID = "operation"
	ended, cancel := context.WithCancel(context.Background())
	cancel()
	root.d.Lifetime = ended
	if _, observed := root.ProcessEnd(context.Background(), reference); observed {
		t.Fatal("read after the lifetime")
	}
}
