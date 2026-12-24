package capability

import (
	release "github.com/legrch/farol/apps/engine/modules/release/domain"
)

// UpdaterGates returns a fresh private gate on each call.
type UpdaterGates interface {
	Gate() release.StateGate
}
