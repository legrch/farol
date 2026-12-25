package inference

import (
	"context"

	"github.com/legrch/farol/apps/engine/modules/chat/app/ports/capability"
	domaininference "github.com/legrch/farol/apps/engine/modules/chat/domain/inference"
)

// Owners opens one Service over the ports its caller composed.
type Owners struct{}

// Open returns New's owner or its error, never a nil owner with nil error.
func (Owners) Open(options capability.InferenceOptions) (capability.Inference, error) {
	service, err := New(options)
	if err != nil {
		return nil, err
	}
	return owner{service}, nil
}

// owner answers the port's positional shape from the service operation.
type owner struct{ service *Service }

func (o owner) Infer(ctx context.Context, binding domaininference.Binding, input []domaininference.InputItem) (domaininference.Outcome, error) {
	result, err := o.service.Infer(ctx, InferCommand{Binding: binding, Input: input})
	if err != nil {
		// Unreachable by contract; an unread result can never be a refusal.
		return domaininference.Outcome{State: domaininference.Unknown, Code: domaininference.PersistenceUnknown}, err
	}
	return result.Outcome, nil
}

var _ capability.InferenceOwners = Owners{}
