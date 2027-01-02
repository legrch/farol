package settings

import (
	"context"
	"errors"

	"github.com/legrch/farol/apps/engine/kernel/domain/fence"
	"github.com/legrch/farol/pkg/envelope"
	"github.com/legrch/farol/pkg/invocation"
	"github.com/legrch/netgex/rpc"
)

// codeRepeated answers an operation ID already spent. It is no answer about what
// that operation did: the desktop reads it as unknown.
const codeRepeated = "settings_document_repeated"

// once spends the operation ID of a call before anything else of it is looked at. A
// repeated one is refused under a code of its own; an effect without one is refused
// by the method.
func once(claim func(string) error, served invocation.Served) invocation.Served {
	return func(method rpc.Method) envelope.Method {
		asked := served(method)
		handle := asked.Handle
		asked.Handle = func(ctx context.Context, request envelope.Request) (*envelope.Outcome, error) {
			if request.OperationID != "" {
				switch err := claim(request.OperationID); {
				case errors.Is(err, fence.ErrReused):
					return &envelope.Outcome{
						Status: "refused",
						Code:   codeRepeated,
					}, nil
				case err != nil:
					return envelope.InvalidRequest()
				}
			}
			return handle(ctx, request)
		}
		return asked
	}
}
