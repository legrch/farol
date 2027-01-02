package command

import (
	"context"

	repoport "github.com/legrch/farol/apps/engine/modules/computer/app/ports/repo"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/audit"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/process"
)

// auditQuery names one original operation by its build and runtime.
type auditQuery struct {
	OperationID string
	BuildID     string
	RuntimeID   string
}

// ProcessEnd is how one process of this lifetime ended, for the operations log.
// It answers nil for an end this owner has not observed.
func (r *Capability) ProcessEnd(ctx context.Context, reference audit.Reference) *audit.Fact {
	if r.d.Lifetime.Err() != nil {
		return nil
	}
	c, _ := r.read()
	query := auditQuery{
		OperationID: reference.OperationID,
		BuildID:     reference.BuildID,
		RuntimeID:   reference.RuntimeID,
	}
	end, observed := c.audit(query)
	if !observed {
		return nil
	}
	details, available := c.details(ctx, query)
	value := audit.TerminalFact(end, details, available)
	return &value
}

// audit reads only an original, acknowledged publication owned by this
// backend lifetime. It neither resumes work nor restores READ authority.
// Foreign or incomplete references disclose no result.
func (c *call) audit(q auditQuery) (process.TerminalAudit, bool) {
	result, _, kept := c.published(q)
	if kept != nil {
		return kept.audit, kept.observed
	}
	if result == nil {
		return process.TerminalAudit{}, false
	}
	return process.ProjectTerminalAudit(*result)
}

// published is the operation's acknowledged original result and attempt, and
// what stands for its output once that was released.
func (c *call) published(q auditQuery) (*process.Completion, *Attempt, *released) {
	if c.d.Ledger == nil || !c.valid(q.OperationID) || !c.valid(q.BuildID) || !c.valid(q.RuntimeID) {
		return nil, nil, nil
	}
	var result *process.Completion
	var p *Attempt
	var kept *released
	c.d.Ledger.WithGate(func(held repoport.LedgerHeld[*Attempt]) {
		record := held.Attempt(q.OperationID)
		if record == nil || record.Value == nil || record.Value.execution.Publication == "" || !record.Value.execution.Original(q.OperationID) {
			return
		}
		r := record.Value.execution.Result
		if r.Scope.Host.BuildID != q.BuildID || r.Scope.Host.RuntimeID != q.RuntimeID {
			return
		}
		result, p, kept = r, record.Value, record.Value.released
	})
	return result, p, kept
}
