// Package agent says which projects an agent may work in now, over the Codex that
// runs for this account. It grants nothing and starts no task.
package agent

import (
	"context"
	"time"

	"github.com/legrch/farol/apps/engine/modules/task/app/ports/capability"
	"github.com/legrch/farol/apps/engine/modules/task/app/ports/client"
	"github.com/legrch/farol/apps/engine/modules/task/domain/task"
)

// Dependencies are a Service's ports and names. WithTimeout is the context
// function of that name, injected because this layer may not reach it.
type Dependencies struct {
	Publication             capability.AgentPublication
	Hosts                   capability.CodexSelector
	Daemon                  client.CodexDaemon
	Connections             client.CodexConnections
	Folders                 client.CodexFolders
	Models                  capability.AgentModel
	ProfileID, HostID, Home string
	WithTimeout             func(context.Context, time.Duration) (context.Context, context.CancelFunc)
}

// Service shares one preparation of the agent's Codex among its callers.
type Service struct {
	d Dependencies
	// life ends with Close, and the flight with it.
	life context.Context
	end  context.CancelFunc
	// mu guards flight and is never held during IO.
	mu     gate
	flight *flight
}

// gate is a lock held by filling it.
type gate chan struct{}

func (g gate) lock()   { g <- struct{}{} }
func (g gate) unlock() { <-g }

// New is inert. lifetime is the engine's: a preparation ends with it.
func New(lifetime context.Context, d Dependencies) (*Service, error) {
	if lifetime == nil || d.Publication == nil || d.Hosts == nil || d.Daemon == nil || d.Connections == nil || d.Folders == nil ||
		d.Models == nil || d.ProfileID == "" || d.HostID == "" || d.Home == "" || d.WithTimeout == nil {
		return nil, task.ErrUnavailable
	}
	life, end := context.WithCancel(lifetime)
	return &Service{d: d, life: life, end: end, mu: make(gate, 1)}, nil
}
