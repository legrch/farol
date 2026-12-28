package process

import (
	"context"
	"time"

	"github.com/legrch/farol/apps/engine/modules/computer/app/ports/repo"
	processdomain "github.com/legrch/farol/apps/engine/modules/computer/domain/process"
)

// AuditQuery names one original operation by its build and runtime.
type AuditQuery struct{ OperationID, BuildID, RuntimeID string }

// AuditResult is the operation's terminal audit, when this owner observed
// its acknowledged publication.
type AuditResult struct {
	Audit    TerminalAudit
	Observed bool
}

// Audit reads only an original, acknowledged publication owned by this
// backend lifetime. It neither resumes work nor restores READ authority.
// Foreign or incomplete references disclose no result.
func (c *Connector) Audit(query AuditQuery) (*AuditResult, error) {
	result, _, kept := c.published(query)
	if kept != nil {
		return &AuditResult{Audit: kept.audit, Observed: kept.observed}, nil
	}
	if result == nil {
		return &AuditResult{}, nil
	}
	audit, observed := ProjectTerminalAudit(*result)
	return &AuditResult{Audit: audit, Observed: observed}, nil
}

// published is the operation's acknowledged original result and attempt, and
// what stands for its output once that was released.
func (c *Connector) published(query AuditQuery) (*TerminalResult, *Attempt, *released) {
	if c == nil || c.d.Ledger == nil || !c.valid(query.OperationID) || !c.valid(query.BuildID) || !c.valid(query.RuntimeID) {
		return nil, nil, nil
	}
	var result *TerminalResult
	var p *Attempt
	var kept *released
	c.d.Ledger.With(func(held repo.LedgerHeld[*Attempt]) {
		attempt, _ := held.Attempt(query.OperationID)
		if attempt == nil || attempt.publication == "" || attempt.result == nil {
			return
		}
		r := attempt.result
		if r.Scope != attempt.origin || r.Intent.OperationID != query.OperationID || r.Scope.Host.BuildID != query.BuildID || r.Scope.Host.RuntimeID != query.RuntimeID {
			return
		}
		result, p, kept = r, attempt, attempt.released
	})
	return result, p, kept
}

// DetailsResult is the operation's filtered audit details, when available.
type DetailsResult struct {
	Details   processdomain.AuditDetails
	Available bool
}

// Details are projected once from the immutable original retained result.
// The potentially expensive filter runs without an owner lock and is never
// an execution or publication prerequisite.
func (c *Connector) Details(ctx context.Context, query AuditQuery) (*DetailsResult, error) {
	if ctx == nil || ctx.Err() != nil {
		return &DetailsResult{}, nil
	}
	result, p, _ := c.published(query)
	if result == nil || p.auditOnce == nil || p.auditLock == nil {
		return &DetailsResult{}, nil
	}
	p.auditOnce <- struct{}{}
	if !p.auditStarted {
		p.auditStarted = true
		c.project(p, *result)
	}
	<-p.auditOnce
	details, available, final := p.audit(func(*Attempt) {})
	if final {
		return &DetailsResult{Details: details, Available: available}, nil
	}
	timer, stop := c.d.Timers.Timer(100 * time.Millisecond)
	defer stop()
	select {
	case <-p.auditDone:
		details, available, _ = p.audit(func(*Attempt) {})
		return &DetailsResult{Details: details, Available: available}, nil
	case <-ctx.Done():
		p.audit(func(p *Attempt) { p.auditFinal = true })
		return &DetailsResult{}, nil
	case <-timer:
		details, available, _ = p.audit(func(p *Attempt) { p.auditFinal = true })
		return &DetailsResult{Details: details, Available: available}, nil
	}
}

// project starts the one projection of p's details, or finalizes them as
// unavailable when no audit worker is free.
func (c *Connector) project(p *Attempt, result TerminalResult) {
	select {
	case c.d.Slots <- struct{}{}:
		c.projectInSlot(p, result)
	default:
		p.audit(func(p *Attempt) { p.auditFinal = true })
		close(p.auditDone)
	}
}

// projectInSlot runs the projection on the audit worker the caller took.
func (c *Connector) projectInSlot(p *Attempt, result TerminalResult) {
	filter, codec := c.d.Filter, c.d.Codec
	go func() {
		defer func() { <-c.d.Slots; close(p.auditDone) }()
		details, available := ProjectTerminalDetails(result, p.auditCommand, filter, codec)
		p.audit(func(p *Attempt) {
			if !p.auditFinal {
				p.auditDetails, p.auditAvailable, p.auditFinal = details, available, true
			}
		})
	}()
}

// audit runs change and reads the details under p's audit lock; the details
// read are those before change.
func (p *Attempt) audit(change func(*Attempt)) (processdomain.AuditDetails, bool, bool) {
	p.auditLock <- struct{}{}
	defer func() { <-p.auditLock }()
	details, available, final := p.auditDetails, p.auditAvailable, p.auditFinal
	change(p)
	return details, available, final
}

// ProjectQuery projects one command for the audit ledger.
type ProjectQuery struct{ Command string }

// ProjectResult is the filtered audit command, empty when unavailable.
type ProjectResult struct{ Command AuditCommand }

// Project filters one command for the audit ledger.
func (c *Connector) Project(ctx context.Context, query ProjectQuery) (*ProjectResult, error) {
	if !c.ready() || ctx == nil {
		return &ProjectResult{}, nil
	}
	return &ProjectResult{Command: c.filter(ctx, query.Command)}, nil
}
