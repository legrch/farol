package capability

import (
	"context"

	"github.com/legrch/farol/apps/engine/modules/task/domain/codex"
	"github.com/legrch/farol/apps/engine/modules/task/domain/source"
)

// AgentModel is the Codex model that is in force for an agent: that of the saved
// policy, or the runtime's default where none is saved. It refuses with
// task.ErrAgentModel.
type AgentModel interface {
	Effective(context.Context, EffectiveParams) (source.Selection, error)
}

type EffectiveParams struct {
	Config []byte
	Models []codex.RuntimeModel
}
