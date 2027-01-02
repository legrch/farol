package hold

import (
	"context"

	clientport "github.com/legrch/farol/apps/engine/modules/computer/app/ports/client"
)

// AfterFunc schedules the release of a hold when its connection ends.
func (Client) AfterFunc(ctx context.Context, params clientport.AfterFuncParams) func() bool {
	return context.AfterFunc(ctx, params.Release)
}
