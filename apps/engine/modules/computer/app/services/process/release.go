package process

import (
	"context"
	"slices"

	"github.com/legrch/farol/apps/engine/modules/computer/app/ports/client"
	"github.com/legrch/farol/apps/engine/modules/computer/app/ports/repo"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/mutation"
	processdomain "github.com/legrch/farol/apps/engine/modules/computer/domain/process"
)

// released is what an attempt keeps of a published result whose output it no
// longer holds: the digest of the stored result and of every chunk of each
// stream. It does not change once set.
type released struct {
	publication    string
	stdout, stderr [][32]byte
	state          processdomain.State
	audit          processdomain.TerminalAudit
	observed       bool
}

// release leaves the output of a published command to the store: once the
// audit details are projected from it, the retained copy goes, and with the
// engine the child's buffers. Neither collection nor Quit waits for it, and
// until it ran reads are served from memory.
func (c *Connector) release(p *Attempt, operation, publication string, result processdomain.Completion) {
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
	kept := &released{publication: publication, state: result.State(),
		stdout: processdomain.ChunkDigests(result.Observation.Stdout), stderr: processdomain.ChunkDigests(result.Observation.Stderr)}
	kept.audit, kept.observed = processdomain.ProjectTerminalAudit(result)
	facts := result
	facts.Observation.Stdout, facts.Observation.Stderr = nil, nil
	c.d.Ledger.With(func(held repo.LedgerHeld[*Attempt]) {
		if current, _ := held.Attempt(operation); current == p {
			p.execution.Result, p.service, p.released = &facts, nil, kept
		}
	})
}

// stored reads a released command from the store under the same READ
// authority. The facts are the ones held, and the store gives only the chunks
// this window needs, which must be the published ones: a store that cannot give
// them back is an unknown outcome, never other or empty output.
func (c *Connector) stored(ctx context.Context, lease *readLease, operation string, p *Attempt, kept released, facts processdomain.Completion,
	workspace client.ObservationWorkspace, request OutputCommand) (*ReadResult, error) {
	if workspace == nil && !facts.Intent.Seal.Full {
		return nil, refuse("PROCESS_UNAVAILABLE")
	}
	current := c.guard(lease, operation, p)
	if err := current.check(ctx); err != nil {
		return nil, err
	}
	reader, err := newRetained(facts, kept.state, current, workspace, c.d.Clock)
	if err != nil {
		return nil, err
	}
	// A request that names no part of this result does not reach the store.
	if err := reader.selects(request); err != nil {
		return nil, processdomain.Refused(err)
	}
	published := facts.Observation
	window := request.window().Relative(published)
	stdout := processdomain.WindowChunks("stdout", kept.stdout, published.StdoutBytes, window.StdoutOffset)
	stderr := processdomain.WindowChunks("stderr", kept.stderr, published.StderrBytes, window.StderrOffset)
	chosen := slices.Concat(stdout, stderr)
	loaded, err := c.d.Journal.LoadProcessOutput(ctx, mutation.Identity{Scope: mutation.ScopeConnector, OperationID: operation,
		OwnerID: facts.Scope.OwnerID, ProfileID: facts.Scope.Host.ProfileID, ComputerID: facts.Scope.ComputerID}, kept.publication, chosen)
	if currentErr := current.check(ctx); currentErr != nil {
		return nil, currentErr
	}
	if err != nil || len(loaded) != len(chosen) {
		return nil, uncertain()
	}
	out, outHeld := processdomain.WindowOf(stdout, loaded[:len(stdout)], published.StdoutBytes, window.StdoutOffset)
	errs, errsHeld := processdomain.WindowOf(stderr, loaded[len(stdout):], published.StderrBytes, window.StderrOffset)
	if !outHeld || !errsHeld {
		return nil, uncertain()
	}
	return observed(reader.answer(ctx, window, out, errs))
}
