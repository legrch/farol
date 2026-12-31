// Package turn is one turn of an agent's task: how one change of a task is
// stored, sent once and settled, and how Codex is asked about it.
package turn

import (
	"github.com/legrch/farol/apps/engine/modules/task/app/ports/capability"
	"github.com/legrch/farol/apps/engine/modules/task/app/ports/client"
	"github.com/legrch/farol/apps/engine/modules/task/domain/task"
)

// Capability takes what every turn shares from composition.
type Capability struct {
	fingerprint client.Fingerprint
	progress    client.ProgressFactory
	// budget keeps the provider inside the deadline its caller fixed.
	budget capability.Budget
}

func New(fingerprint client.Fingerprint, progress client.ProgressFactory, budget capability.Budget) (*Capability, error) {
	if fingerprint == nil || progress == nil || budget == nil {
		return nil, task.ErrUnavailable
	}
	return &Capability{fingerprint: fingerprint, progress: progress, budget: budget}, nil
}
