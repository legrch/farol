package registry

import (
	"context"

	owner "github.com/legrch/farol/apps/engine/modules/task/app/services/registry"
	wire "github.com/legrch/farol/gen/desktop/v1"
	"github.com/legrch/farol/transport/desktop"
)

// open takes the stored tasks into this run and answers the whole state.
func open(service *owner.Service) desktop.Method {
	return effect("Empty", func(ctx context.Context, _ wire.Empty) (*desktop.Outcome, error) {
		result, err := service.Open(ctx, owner.OpenCommand{})
		if err != nil {
			return refusal(err)
		}
		return state(result.State)
	})
}
