package capability

import (
	"context"

	release "github.com/legrch/farol/apps/engine/modules/release/domain"
)

// UpdaterProtocol is one bound request's protocol owner.
type UpdaterProtocol interface {
	Request(context.Context) (release.HelperRequest, error)
	BuildSlotBinding(context.Context) ([]byte, error)
	BuildHandoff(ctx context.Context, phase string, code *string) ([]byte, error)
	ValidateContinuation(context.Context, []byte) error
	BuildRelaunchArguments(ctx context.Context, completion string, self release.HelperSelfIdentity) ([]string, error)
}

// UpdaterProtocols binds one captured request.
type UpdaterProtocols interface {
	Bind(context.Context, []byte) (UpdaterProtocol, error)
}
