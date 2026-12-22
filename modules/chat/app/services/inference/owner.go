package inference

import (
	"context"

	chatport "github.com/legrch/farol/modules/chat/app/port"
	domaininference "github.com/legrch/farol/modules/chat/domain/inference"
)

// Owners opens one Service over the ports its caller composed.
type Owners struct{}

// Open returns New's owner or its error, never a nil owner with nil error.
func (Owners) Open(options chatport.InferenceOptions) (chatport.Inference, error) {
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

var _ chatport.InferenceOwners = Owners{}
