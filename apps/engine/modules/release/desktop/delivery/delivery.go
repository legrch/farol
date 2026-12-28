// Package delivery is the desktop adapter of the work that brings updates in and
// removes the images they leave: the release.delivery.* methods. begin starts one
// piece of it for its owner, wait follows that piece to its end, and cancel gives
// up what is still on the network.
package delivery

import (
	owner "github.com/legrch/farol/apps/engine/modules/release/app/services/delivery"
	"github.com/legrch/farol/apps/engine/modules/release/app/services/sweep"
	"github.com/legrch/farol/apps/engine/modules/release/app/services/work"
	"github.com/legrch/farol/pkg/envelope"
)

// Adapter gives the commands of both owners to the one service that runs them.
type Adapter struct {
	works   *work.Service
	updates *owner.Service
	sweeper *sweep.Service
}

// New builds the adapter. It starts nothing.
func New(works *work.Service, updates *owner.Service, sweeper *sweep.Service) *Adapter {
	return &Adapter{works: works, updates: updates, sweeper: sweeper}
}

// Methods exposes the owner. cancel may wait, and one that overtakes a begin refuses
// what that would have begun.
func (a *Adapter) Methods() map[string]envelope.Method {
	return map[string]envelope.Method{
		"release.delivery.begin":  {Handle: a.begin},
		"release.delivery.wait":   {Concurrent: true, Handle: a.wait},
		"release.delivery.cancel": {Concurrent: true, Handle: a.cancel},
	}
}
