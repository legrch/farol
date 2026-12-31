package capability

import (
	"context"

	"github.com/legrch/farol/apps/engine/modules/computer/domain/audit"
)

// OperationsLog writes a row of the engine's own to the operations log. It
// answers no error: a row that cannot be written is left out and counted, and
// changes nothing else.
type OperationsLog interface {
	Write(context.Context, audit.Own)
}
