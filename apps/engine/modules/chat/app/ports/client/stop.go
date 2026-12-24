package client

import (
	"context"

	"github.com/legrch/farol/apps/engine/modules/chat/domain/turn"
)

// Page asks the ChatGPT page of a Route B thread to stop the turn numbered epoch.
//
// A grant to press Send cannot be revoked from the owner's process, so the page
// alone can fence its own dispatch, and StopCancelled is its promise: the page
// proved the stop, it has fenced the epoch, it uses no grant of that epoch
// afterwards, also none already given, and it has reported the outcome of every
// grant it used before it answers. A page that cannot promise all of that answers
// StopUnknown. StopChanged, StopUnbound and StopIdle say that nothing was
// clicked and fence nothing. Anything else counts as unknown.
//
// Stop must return once ctx has ended, and in finite time in any case.
type Page interface {
	Stop(ctx context.Context, thread string, epoch uint64) turn.Stop
}
