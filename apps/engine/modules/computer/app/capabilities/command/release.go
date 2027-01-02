package command

import (
	repoport "github.com/legrch/farol/apps/engine/modules/computer/app/ports/repo"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/process"
)

// released is what an attempt keeps of a published result whose output it no
// longer holds: the digest of the stored result and of every chunk of each
// stream. It does not change once set.
type released struct {
	publication string
	stdout      [][32]byte
	stderr      [][32]byte
	state       process.State
	audit       process.TerminalAudit
	observed    bool
}

// release leaves the output of a published command to the store: once the
// audit details are projected from it, the retained copy goes, and with the
// engine the child's buffers. Neither collection nor Quit waits for it, and
// until it ran reads are served from memory.
func (c *call) release(p *Attempt, operation, publication string, result process.Completion) {
	if p.auditOnce == nil || p.auditLock == nil {
		return
	}
	// A busy audit worker is waited for, so that the details are not lost.
	select {
	case c.d.Slots <- struct{}{}:
	case <-c.d.Lifetime.Done():
		return
	}
	p.auditOnce <- struct{}{}
	if p.auditStarted {
		<-c.d.Slots
	} else {
		p.auditStarted = true
		c.projectInSlot(p, result)
	}
	<-p.auditOnce
	select {
	case <-p.auditDone:
	case <-c.d.Lifetime.Done():
		return
	}
	kept := &released{
		publication: publication,
		state:       result.State(),
		stdout:      process.ChunkDigests(result.Observation.Stdout),
		stderr:      process.ChunkDigests(result.Observation.Stderr),
	}
	kept.audit, kept.observed = process.ProjectTerminalAudit(result)
	facts := result
	facts.Observation.Stdout, facts.Observation.Stderr = nil, nil
	c.d.Ledger.WithGate(func(held repoport.LedgerHeld[*Attempt]) {
		if record := held.Attempt(operation); record != nil && record.Value == p {
			if facts.Observation.GroupCleanup == process.CleanupConfirmed {
				p.shown, p.folder = "", ""
			}
			p.execution.Result, p.service, p.released = &facts, nil, kept
		}
	})
}
