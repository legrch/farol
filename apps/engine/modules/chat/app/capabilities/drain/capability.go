// Package drain ends one run of the engine, so that the next one can take over.
// It owns the order: which owner is sealed, joined, frozen and released before
// which, and where a failure stops the rest. The owners of each module are given
// to it as one port, whose methods are named by what they end.
package drain

import (
	"context"

	"github.com/legrch/farol/apps/engine/kernel/app/pkg/clock"
	capabilityport "github.com/legrch/farol/apps/engine/modules/chat/app/ports/capability"
)

// Deps are the owners of one run.
type Deps struct {
	Run       capabilityport.Run
	Listener  capabilityport.Listener
	Deadlines clock.Deadlines
	Chat      capabilityport.ChatOwners
	Computer  capabilityport.ComputerOwners
	Task      capabilityport.TaskOwners
}

// Capability ends one run.
type Capability struct {
	deps Deps
}

func New(deps Deps) *Capability {
	return &Capability{deps: deps}
}

// inOrder runs the steps one after another. The first failed step ends it.
func inOrder(ctx context.Context, steps ...func(context.Context) error) error {
	for _, step := range steps {
		if err := step(ctx); err != nil {
			return err
		}
	}
	return nil
}
