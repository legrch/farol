//go:build darwin || linux

package probe

import (
	"context"

	clientport "github.com/legrch/farol/apps/engine/modules/task/app/ports/client"
	"github.com/legrch/farol/apps/engine/modules/task/domain/codex"
)

// Pick checks the executable behind a name and compares it with any expected selection.
func (c *Client) Pick(ctx context.Context, input clientport.PickParams) (codex.Probed, error) {
	name, expected := input.Name, input.Expected

	before, err := read(ctx, name)
	if err != nil {
		return codex.Probed{}, err
	}
	if expected != nil && (before.path != expected.Path || before.sha256 != expected.SHA256) {
		return codex.Probed{}, refuse(codex.CandidateStale)
	}
	return c.examine(ctx, name, before)
}
