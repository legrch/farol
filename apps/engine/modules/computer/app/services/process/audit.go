package process

import (
	"context"

	"github.com/legrch/farol/apps/engine/modules/computer/app/ports/repo"
	processdomain "github.com/legrch/farol/apps/engine/modules/computer/domain/process"
)

// AuditQuery names one original operation by its build and runtime.
type AuditQuery struct{ OperationID, BuildID, RuntimeID string }

// AuditResult is the operation's terminal audit, when this owner observed
// its acknowledged publication.
type AuditResult struct {
	Audit    processdomain.TerminalAudit
	Observed bool
}

// Audit reads only an original, acknowledged publication owned by this
// backend lifetime. It neither resumes work nor restores READ authority.
// Foreign or incomplete references disclose no result.
func (c *Service) Audit(_ context.Context, query AuditQuery) (*AuditResult, error) {
	result, _, kept := c.published(query)
	if kept != nil {
		return &AuditResult{Audit: kept.audit, Observed: kept.observed}, nil
	}
	if result == nil {
		return &AuditResult{}, nil
	}
	audit, observed := processdomain.ProjectTerminalAudit(*result)
	return &AuditResult{Audit: audit, Observed: observed}, nil
}

// published is the operation's acknowledged original result and attempt, and
// what stands for its output once that was released.
func (c *Service) published(query AuditQuery) (*processdomain.Completion, *Attempt, *released) {
	if c == nil || c.d.Ledger == nil || !c.valid(query.OperationID) || !c.valid(query.BuildID) || !c.valid(query.RuntimeID) {
		return nil, nil, nil
	}
	var result *processdomain.Completion
	var p *Attempt
	var kept *released
	c.d.Ledger.With(func(held repo.LedgerHeld[*Attempt]) {
		attempt, _ := held.Attempt(query.OperationID)
		if attempt == nil || attempt.execution.Publication == "" || !attempt.execution.Original(query.OperationID) {
			return
		}
		r := attempt.execution.Result
		if r.Scope.Host.BuildID != query.BuildID || r.Scope.Host.RuntimeID != query.RuntimeID {
			return
		}
		result, p, kept = r, attempt, attempt.released
	})
	return result, p, kept
}
