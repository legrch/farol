package client

import (
	"context"

	"github.com/legrch/farol/modules/chat/domain/turn"
)

// Page asks the ChatGPT page of a Route B thread to stop the turn numbered epoch.
// It answers StopCancelled only with the page's own proof, and StopChanged,
// StopUnbound or StopIdle only when nothing was clicked; anything else counts as
// unknown. It must return once ctx has ended.
type Page interface {
	Stop(ctx context.Context, thread string, epoch uint64) turn.Stop
}
