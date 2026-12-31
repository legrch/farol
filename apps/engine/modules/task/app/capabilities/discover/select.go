package discover

import (
	"context"

	"github.com/legrch/farol/apps/engine/modules/task/app/ports/capability"
	"github.com/legrch/farol/apps/engine/modules/task/domain/codex"
)

var _ capability.CodexSelector = (*Capability)(nil)

// Select answers the one executable an agent may be started with. The saved one,
// the zero value where none was saved, is taken where it is still what was
// saved, without a search; then the offered ones in the order of a search.
// Nothing that needs the owner's choice and nothing refused is run. Where none
// qualifies, the refusal is that of the first one that was run. It starts no
// task and opens no connection.
func (c *Capability) Select(ctx context.Context, saved codex.Expected) (codex.Probed, error) {
	var first error
	var tried codex.Expected
	if saved.Path != "" {
		kept := c.read(ctx, saved.Path)
		if kept != nil && kept.Verdict == codex.Offer && expectation(*kept) == saved {
			probed, err := c.qualify(ctx, *kept)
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
		probed, err := c.qualify(ctx, candidate)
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
		return codex.Probed{}, &codex.Failure{Code: codex.HostNotConfigured}
	}
	return codex.Probed{}, first
}

func expectation(candidate codex.Candidate) codex.Expected {
	return codex.Expected{Path: candidate.Path, SHA256: candidate.Digest}
}

// qualify runs an offered file once for as long as it stays that file. Only a
// proof that qualifies is kept. Two callers at once may both run it.
func (c *Capability) qualify(ctx context.Context, candidate codex.Candidate) (codex.Probed, error) {
	key := measurement{candidate.Path, candidate.Identity}
	c.mu.lock()
	probed, known := c.qualified[key]
	c.mu.unlock()
	if known {
		return probed, nil
	}
	expected := expectation(candidate)
	probed, err := c.d.Probe.Pick(ctx, candidate.Path, &expected)
	if err != nil {
		return codex.Probed{}, err
	}
	if refused := probed.Delegable(); refused != nil {
		return codex.Probed{}, refused
	}
	c.mu.lock()
	defer c.mu.unlock()
	c.qualified[key] = probed
	return probed, nil
}
