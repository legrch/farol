package process

import (
	"context"
	"crypto/sha256"

	"github.com/legrch/farol/modules/computer/app/ports/repo"
	"github.com/legrch/farol/modules/computer/domain/mutation"
)

// released is what an attempt keeps of a published result whose output it no
// longer holds. It does not change once set.
type released struct {
	stdout, stderr [sha256.Size]byte
	audit          TerminalAudit
	observed       bool
}

// holds reports that result is the published one: the facts the attempt kept,
// and the same bytes of output.
func (k released) holds(result, facts TerminalResult) bool {
	return ValidTerminalResult(result) && result.Scope == facts.Scope && sameIntent(result.Intent, facts.Intent) &&
		sameTerminalFacts(result.Observation, facts.Observation) &&
		sha256.Sum256(result.Observation.Stdout) == k.stdout && sha256.Sum256(result.Observation.Stderr) == k.stderr
}

// release leaves the output of a published command to the store: once the
// audit details are projected from it, the retained copy goes, and with the
// engine the child's buffers. Neither collection nor Quit waits for it, and
// until it ran reads are served from memory.
func (c *Connector) release(p *Attempt, operation string, result TerminalResult) {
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
	kept := &released{stdout: sha256.Sum256(result.Observation.Stdout), stderr: sha256.Sum256(result.Observation.Stderr)}
	kept.audit, kept.observed = ProjectTerminalAudit(result)
	facts := result
	facts.Observation.Stdout, facts.Observation.Stderr = nil, nil
	c.d.Ledger.With(func(held repo.LedgerHeld[*Attempt]) {
		if current, _ := held.Attempt(operation); current == p {
			p.result, p.service, p.released = &facts, nil, kept
		}
	})
}

// stored reads a released command from the store under the same READ
// authority. Only the published result answers: a store that cannot give it
// back is an unknown outcome, never other or empty output.
func (c *Connector) stored(ctx context.Context, lease *ReadLease, operation string, p *Attempt, kept released, facts TerminalResult,
	workspace ObservationWorkspace, request OutputCommand) (*ReadResult, error) {
	if c.d.Results == nil || workspace == nil {
		return nil, refuse("PROCESS_UNAVAILABLE")
	}
	current := &guard{ReadLease: lease, c: c, operation: operation, original: p}
	if err := current.check(ctx); err != nil {
		return nil, err
	}
	result, err := c.d.Results.LoadProcessTerminal(ctx, mutation.Identity{Scope: mutation.ScopeConnector, OperationID: operation,
		OwnerID: facts.Scope.OwnerID, ProfileID: facts.Scope.Host.ProfileID, ComputerID: facts.Scope.ComputerID})
	if currentErr := current.check(ctx); currentErr != nil {
		return nil, currentErr
	}
	if err != nil || result == nil || !kept.holds(*result, facts) {
		return nil, uncertain()
	}
	reader, err := NewRetainedObserver(*result, current, workspace, c.d.Clock)
	if err != nil {
		return nil, err
	}
	return observed(reader.Read(ctx, request))
}
