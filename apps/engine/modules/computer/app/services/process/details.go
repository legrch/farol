package process

import (
	"context"
	"time"

	"github.com/legrch/farol/apps/engine/modules/computer/domain/output"
	processdomain "github.com/legrch/farol/apps/engine/modules/computer/domain/process"
)

// DetailsQuery names one original operation by its build and runtime.
type DetailsQuery struct{ OperationID, BuildID, RuntimeID string }

// DetailsResult is the operation's filtered audit details, when available.
type DetailsResult struct {
	Details   processdomain.AuditDetails
	Available bool
}

// Details are projected once from the immutable original retained result.
// The potentially expensive filter runs without an owner lock and is never
// an execution or publication prerequisite.
func (c *Service) Details(ctx context.Context, query DetailsQuery) (*DetailsResult, error) {
	if ctx == nil || ctx.Err() != nil {
		return &DetailsResult{}, nil
	}
	result, p, _ := c.published(AuditQuery(query))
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
func (c *Service) project(p *Attempt, result processdomain.Completion) {
	select {
	case c.d.Slots <- struct{}{}:
		c.projectInSlot(p, result)
	default:
		p.audit(func(p *Attempt) { p.auditFinal = true })
		close(p.auditDone)
	}
}

// projectInSlot runs the projection on the audit worker the caller took.
func (c *Service) projectInSlot(p *Attempt, result processdomain.Completion) {
	filter := c.d.Filter
	var size output.Size
	if c.d.Codec != nil {
		size = c.d.Codec.Size
	}
	go func() {
		defer func() { <-c.d.Slots; close(p.auditDone) }()
		details, available := output.Details(result, p.auditCommand, filter, size)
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
