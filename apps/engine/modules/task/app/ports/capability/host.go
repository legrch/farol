package capability

import (
	"context"

	"github.com/legrch/farol/apps/engine/modules/task/domain/codex"
)

// CodexSelector answers the executable an agent may be started with, as it was
// proven. The saved one is the zero value where none was saved.
type CodexSelector interface {
	Select(ctx context.Context, saved codex.Expected) (codex.Probed, error)
}
