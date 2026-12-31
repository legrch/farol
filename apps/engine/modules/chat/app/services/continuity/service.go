// Package continuity keeps what earlier versions stored of the context of task
// conversations: a launch recovers it once, and a task that is gone loses it.
package continuity

import (
	"context"

	"github.com/legrch/farol/apps/engine/kernel/domain/failure"
	"github.com/legrch/farol/apps/engine/modules/chat/domain/session"
)

// errNoStore: the launch has no state directory, so no context store.
var errNoStore = failure.New(failure.Unavailable, "TASK_STATE_UNAVAILABLE")

// contextOwner is what the recovery asks of the continuity over the store.
type contextOwner interface {
	Restore(context.Context, RestoreCommand) (*RestoreResult, error)
	Delete(context.Context, DeleteCommand) (*DeleteResult, error)
}

// Service is the recovery of one launch. A nil one is of a launch that has no
// store: it recovers nothing and concludes nothing.
type Service struct {
	fences   *HeldFences
	contexts contextOwner

	// turn is held over the one recovery and over each removal: a recovery that
	// read a context before its removal would raise a fence nobody lowers.
	turn      chan struct{}
	attempted bool
	// fence is written once, before concluded is closed; a connector start
	// reads it while a recovery may still run.
	fence     session.Fence
	concluded chan struct{}
}

// New recovers contexts where the records of fences ask for it. The
// contexts lower and release through the same fences.
func New(fences *HeldFences, contexts contextOwner) *Service {
	return &Service{fences: fences, contexts: contexts, turn: make(chan struct{}, 1), concluded: make(chan struct{})}
}
