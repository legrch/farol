package command

import (
	"context"
	"time"

	"github.com/legrch/farol/apps/engine/modules/computer/domain/output"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/process"
)

// details are projected once from the immutable original retained result.
// The potentially expensive filter runs without an owner lock and is never
// an execution or publication prerequisite.
func (c *call) details(ctx context.Context, q auditQuery) (process.AuditDetails, bool) {
	var none process.AuditDetails
	if ctx == nil || ctx.Err() != nil {
		return none, false
	}
	result, p, _ := c.published(q)
	if result == nil || p.auditOnce == nil || p.auditLock == nil {
		return none, false
	}
	p.auditOnce <- struct{}{}
	if !p.auditStarted {
		p.auditStarted = true
		c.project(p, *result)
	}
	<-p.auditOnce
	details, available, final := p.audit(func(*Attempt) {})
	if final {
		return details, available
	}
	timer, stop := c.d.Timers.Timer(100 * time.Millisecond)
	defer stop()
	select {
	case <-p.auditDone:
		details, available, _ = p.audit(func(*Attempt) {})
		return details, available
	case <-ctx.Done():
		p.audit(func(p *Attempt) { p.auditFinal = true })
		return none, false
	case <-timer:
		details, available, _ = p.audit(func(p *Attempt) { p.auditFinal = true })
		return details, available
	}
}

// project starts the one projection of p's details, or finalizes them as
// unavailable when no audit worker is free.
func (c *call) project(p *Attempt, result process.Completion) {
	select {
	case c.d.Slots <- struct{}{}:
		c.projectInSlot(p, result)
	default:
		p.audit(func(p *Attempt) { p.auditFinal = true })
		close(p.auditDone)
	}
}

// projectInSlot runs the projection on the audit worker the caller took.
func (c *call) projectInSlot(p *Attempt, result process.Completion) {
	var filter output.Filter
	if c.d.Filter != nil {
		filter = c.d.Filter.Mask
	}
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
func (p *Attempt) audit(change func(*Attempt)) (process.AuditDetails, bool, bool) {
	p.auditLock <- struct{}{}
	defer func() { <-p.auditLock }()
	details, available, final := p.auditDetails, p.auditAvailable, p.auditFinal
	change(p)
	return details, available, final
}
