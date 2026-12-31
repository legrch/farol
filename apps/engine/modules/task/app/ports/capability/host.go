package capability

import (
	"context"

	"github.com/legrch/farol/apps/engine/modules/task/domain/codex"
)

// CodexSelector answers an executable as it was proven: by Select one that an
// agent may be started with, by Stopping one over which a running turn may be
// stopped, found by the same search. The saved one is the zero value where none
// was saved.
type CodexSelector interface {
	Select(ctx context.Context, saved codex.Expected) (codex.Probed, error)
	Stopping(ctx context.Context, saved codex.Expected) (codex.Probed, error)
}
