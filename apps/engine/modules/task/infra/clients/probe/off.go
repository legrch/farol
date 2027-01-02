package probe

import (
	"context"

	clientport "github.com/legrch/farol/apps/engine/modules/task/app/ports/client"
	"github.com/legrch/farol/apps/engine/modules/task/domain/codex"
)

// Off is the probe of a holder that only searches for Codex and runs none.
func Off() clientport.CodexPick {
	return off{}
}

type off struct{}

// Pick runs nothing and proves nothing.
func (off) Pick(context.Context, clientport.PickParams) (codex.Probed, error) {
	return codex.Probed{}, refuse(codex.ProbeFailed)
}
