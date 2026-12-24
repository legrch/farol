package registry

import (
	"context"

	owner "github.com/legrch/farol/apps/engine/modules/task/app/services/registry"
	wire "github.com/legrch/farol/gen/desktop/v1"
	"github.com/legrch/farol/pkg/envelope"
)

// read answers the whole state.
func read(service *owner.Service) envelope.Method {
	return envelope.Method{Handle: func(ctx context.Context, r envelope.Request) (*envelope.Outcome, error) {
		var body wire.Empty
		if !envelope.DecodeRead(r, "Empty", &body) {
			return envelope.InvalidRequest()
		}
		result, err := service.Read(ctx, owner.ReadQuery{})
		if err != nil {
			return refusal(err)
		}
		return state(result.State)
	}}
}
