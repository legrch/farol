package shell

import (
	"context"

	"github.com/legrch/farol/apps/engine/modules/computer/app/port"
	"github.com/legrch/farol/apps/engine/modules/computer/app/ports/client"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/authority"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/process"
	nativeprocess "github.com/legrch/farol/apps/engine/modules/computer/infra/process"
)

// Fixture is a test seam for the boot tests that drive a Factory over a real
// connector lease with synthetic native steps. Production code never
// constructs it. It builds a Factory without the support checks of New and
// replaces the scratch allocation, live root witness and preparation steps.
type Fixture struct {
	Config         Config
	Lifetime       context.Context
	Clock          port.Clock
	Valid          func(string) bool
	ProtectedState *nativeprocess.ProtectedBundle
	Scratch        func(context.Context) (Scratch, error)
	RootIdentity   func(string) (authority.RootIdentity, error)
	Prepare        func(context.Context, nativeprocess.Command, nativeprocess.SeatbeltSelection, process.Invocation) (client.Selected, error)
}

// Factory returns a Factory with exactly the fixture's steps.
func (f *Fixture) Factory() *Factory {
	return &Factory{config: f.Config, lifetime: f.Lifetime, clock: f.Clock, valid: f.Valid, protectedState: f.ProtectedState,
		scratch: f.Scratch, rootIdentity: f.RootIdentity, prepare: f.Prepare}
}
