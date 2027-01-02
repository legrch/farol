package connector

import (
	"context"

	clientport "github.com/legrch/farol/apps/engine/modules/computer/app/ports/client"
)

type Holds struct{}

// AfterFunc schedules the release of a hold when its connection ends.
func (Holds) AfterFunc(ctx context.Context, params clientport.AfterFuncParams) func() bool {
	return context.AfterFunc(ctx, params.Release)
}
