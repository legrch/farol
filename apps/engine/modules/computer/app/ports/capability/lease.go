package capability

import (
	"time"

	"github.com/legrch/farol/apps/engine/modules/computer/domain/authority"

	repoport "github.com/legrch/farol/apps/engine/modules/computer/app/ports/repo"
)

// FullObservation selects an ordinary observation lease under Shell authority.
// It is never a capability stored in a grant or accepted for a file operation.
const FullObservation authority.Capability = "process.full.observe"

// Execution is the SAME immutable lease selected before this operation. Neither
// construction nor Binding grants admission. There is no renewal method here.
type Execution interface {
	ExecutionAccessRepository
	Deadline() time.Time
}

// ExecutionAccessRepository is one already admitted operation's immutable access
// lease. Binding is an independent correlation value; WithSnapshot remains the
// sole current-owner gate. Composition must reuse this same lease for every phase.
type ExecutionAccessRepository interface {
	repoport.AccessRepository
	Binding() authority.Binding
}
