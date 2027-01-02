package lock

import (
	"sync"

	"github.com/legrch/farol/apps/engine/kernel/app/pkg/gate"
)

// NewGate returns a fresh gate that serializes one connector's calls.
func (Client) NewGate() gate.Gate {
	return &sync.Mutex{}
}
