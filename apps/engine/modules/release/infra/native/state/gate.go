// Package state supplies the local serialization mechanism for Release owners.
package state

import (
	release "github.com/legrch/farol/apps/engine/modules/release/domain"
	"sync"
)

// New returns a fresh gate. Share the migration Service across consumers, never
// construct a new admission owner merely because its state gate is shared.
func New() release.StateGate { return &sync.Mutex{} }
