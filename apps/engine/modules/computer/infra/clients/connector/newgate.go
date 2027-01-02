package connector

import (
	"sync"

	"github.com/legrch/farol/apps/engine/kernel/app/pkg/gate"
)

type Locks struct{}

func (Locks) NewGate() gate.Gate {
	return &sync.Mutex{}
}
