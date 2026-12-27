// Package binding holds one turn's runtime to the binding composition selected.
package binding

import (
	"github.com/legrch/farol/apps/engine/modules/task/app/ports/peer"
	"github.com/legrch/farol/apps/engine/modules/task/domain/task"
)

// Capability is the authority of one already selected route.
type Capability struct {
	selected task.Binding
	delegate peer.Authority
}

// The role the task service asks of the capability.
var _ peer.Authority = (*Capability)(nil)

// New keeps one already selected route on its binding. The delegate still owns
// fresh physical, account, model and parent authority; a changed resolver cannot
// substitute a model.
func New(selected task.Binding, delegate peer.Authority) *Capability {
	return &Capability{selected: selected, delegate: delegate}
}
