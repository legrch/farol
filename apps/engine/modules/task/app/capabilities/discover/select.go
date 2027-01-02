package discover

import (
	"context"

	capabilityport "github.com/legrch/farol/apps/engine/modules/task/app/ports/capability"
	clientport "github.com/legrch/farol/apps/engine/modules/task/app/ports/client"
	"github.com/legrch/farol/apps/engine/modules/task/domain"
	"github.com/legrch/farol/apps/engine/modules/task/domain/codex"
)

var _ capabilityport.CodexSelector = (*Capability)(nil)

// Select answers the one executable an agent may be started with. The saved one,
// the zero value where none was saved, is taken where it is still what was
// saved, without a search; then the offered ones in the order of a search.
// Nothing that needs the owner's choice and nothing refused is run. Where none
// qualifies, the refusal is that of the first one that was run. It starts no
// task and opens no connection.
func (c *Capability) Select(ctx context.Context, saved codex.Expected) (codex.Probed, error) {
	return c.choose(ctx, saved, codex.Probed.Delegable)
}

// demand refuses a proof that lacks what its caller needs.
type demand func(codex.Probed) *domain.CodexFailure

// choose is the search of Select under the demand of its caller.
func (c *Capability) choose(ctx context.Context, saved codex.Expected, needs demand) (codex.Probed, error) {
	var first error
	var tried codex.Expected
	if saved.Path != "" {
		kept := c.read(ctx, saved.Path)
		if kept != nil && kept.Verdict == codex.Offer && expectation(*kept) == saved {
			probed, err := c.qualify(ctx, *kept, needs)
			if err == nil {
				return probed, nil
			}
			first, tried = err, saved
		}
	}
	found, err := c.Discover(ctx)
	if err != nil {
		return codex.Probed{}, err
	}
	for _, candidate := range found.Candidates {
		if ctx.Err() != nil {
			break
		}
		if candidate.Verdict != codex.Offer || expectation(candidate) == tried {
			continue
		}
		probed, err := c.qualify(ctx, candidate, needs)
		if err == nil {
			return probed, nil
		}
		if first == nil {
			first = err
		}
	}
	if ctx.Err() != nil {
		return codex.Probed{}, ctx.Err()
	}
	if first == nil {
		return codex.Probed{}, &domain.CodexFailure{Code: codex.HostNotConfigured}
	}
	return codex.Probed{}, first
}

func expectation(candidate codex.Candidate) codex.Expected {
	return codex.Expected{
		Path:   candidate.Path,
		SHA256: candidate.Digest,
	}
}

// qualify runs an offered file once for as long as it stays that file. Only a
// proof that met the demand it was run for is kept, and it answers a later ask
// only where it meets that one too. Two callers at once may both run it.
func (c *Capability) qualify(ctx context.Context, candidate codex.Candidate, needs demand) (codex.Probed, error) {
	key := measurement{candidate.Path, candidate.Identity}
	c.mu.Lock()
	probed, known := c.qualified[key]
	c.mu.Unlock()
	if known && needs(probed) == nil {
		return probed, nil
	}
	expected := expectation(candidate)
	probed, err := c.d.Probe.Pick(ctx, clientport.PickParams{
		Name:     candidate.Path,
		Expected: &expected,
	})
	if err != nil {
		return codex.Probed{}, err
	}
	if refused := needs(probed); refused != nil {
		return codex.Probed{}, refused
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	c.qualified[key] = probed
	return probed, nil
}
