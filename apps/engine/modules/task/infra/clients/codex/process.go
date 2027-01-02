package codex

import (
	"sync"

	boundaryclient "github.com/legrch/farol/apps/engine/modules/task/infra/clients/boundary"
)

// clientProcess retains the original termination result even when proxy.fail
// discards it. Every proxy failure and Close shares this one termination attempt.
type clientProcess struct {
	boundaryclient.Process
	once sync.Once
	err  error
}

func (p *clientProcess) Close() error {
	p.once.Do(func() { p.err = p.Process.Close() })
	return p.err
}
