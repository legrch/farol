//go:build darwin || linux

package probe

import (
	"context"

	"github.com/legrch/farol/apps/engine/modules/task/domain/codex"
)

// Pick is Probe for an executable that nothing is saved of: the name may lead
// through a link, and where a search read it, it has to be what was read.
func (c *Client) Pick(ctx context.Context, name string, expected *codex.Expected) (codex.Probed, error) {
	before, err := read(ctx, name)
	if err != nil {
		return codex.Probed{}, err
	}
	if expected != nil && (before.path != expected.Path || before.sha256 != expected.SHA256) {
		return codex.Probed{}, refuse(codex.CandidateStale)
	}
	return c.examine(ctx, name, before, codex.ProbeFailed)
}
