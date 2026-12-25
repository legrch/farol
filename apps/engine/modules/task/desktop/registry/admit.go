package registry

import (
	"context"

	owner "github.com/legrch/farol/apps/engine/modules/task/app/services/registry"
	wire "github.com/legrch/farol/gen/desktop/v1"
	"github.com/legrch/farol/pkg/envelope"
)

func admit(service *owner.Service) envelope.Method {
	return effect("Empty", func(ctx context.Context, _ wire.Empty) (*envelope.Outcome, error) {
		result, err := service.Admit(ctx, owner.AdmitCommand{})
		if err != nil {
			return refusal(err)
		}
		return change(result.Change)
	})
}
