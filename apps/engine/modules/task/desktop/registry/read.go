package registry

import (
	"context"

	owner "github.com/legrch/farol/apps/engine/modules/task/app/services/registry"
	wire "github.com/legrch/farol/gen/desktop/v1"
	"github.com/legrch/farol/transport/desktop"
)

// read answers the whole state.
func read(service *owner.Service) desktop.Method {
	return desktop.Method{Handle: func(ctx context.Context, r desktop.Request) (*desktop.Outcome, error) {
		var body wire.Empty
		if !desktop.DecodeRead(r, "Empty", &body) {
			return desktop.InvalidRequest()
		}
		result, err := service.Read(ctx, owner.ReadQuery{})
		if err != nil {
			return refusal(err)
		}
		return state(result.State)
	}}
}
