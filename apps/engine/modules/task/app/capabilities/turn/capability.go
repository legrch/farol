// Package turn is one turn of an agent's task: how one change of a task is
// stored, sent once and settled, and how Codex is asked about it.
package turn

import (
	capabilityport "github.com/legrch/farol/apps/engine/modules/task/app/ports/capability"
	clientport "github.com/legrch/farol/apps/engine/modules/task/app/ports/client"
	"github.com/legrch/farol/apps/engine/modules/task/domain"
)

// Capability takes what every turn shares from composition.
type Capability struct {
	progress clientport.ProgressRecorders
	// budget keeps the provider inside the deadline its caller fixed.
	budget capabilityport.Budget
}

func New(progress clientport.ProgressRecorders, budget capabilityport.Budget) (*Capability, error) {
	if progress == nil || budget == nil {
		return nil, domain.ErrUnavailable
	}
	return &Capability{
		progress: progress,
		budget:   budget,
	}, nil
}
