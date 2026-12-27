package capability

import (
	"context"

	release "github.com/legrch/farol/apps/engine/modules/release/domain"
	updaterdomain "github.com/legrch/farol/apps/engine/modules/release/domain/updater"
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

// ClosedChecks observes the original operation and closure before launch,
// before exposure of the request and after the acknowledgement. Record moves
// from dispatch intent to PID, then to that PID with its measured start.
type ClosedChecks interface {
	Record(ctx context.Context, op release.Operation, record string, child release.HelperSelfIdentity) (string, error)
	Inspect(ctx context.Context, input release.HelperRequest, record string, child release.HelperSelfIdentity, acknowledged bool) (updaterdomain.Closure, error)
}

// ClosedProtocols binds one frozen request for the sending side.
type ClosedProtocols interface {
	BindClosed(context.Context, []byte) (ClosedProtocol, error)
}

type ClosedProtocol interface {
	Request(context.Context) (release.HelperRequest, error)
	ConfirmClosed(context.Context, []byte) ([]byte, error)
	// Refused is the code of an acknowledgement that refuses this very request.
	Refused(ctx context.Context, ack []byte) (code string, err error)
	// Refusal accepts only the terminal line of that same refusal.
	Refusal(ctx context.Context, code string, data []byte) (updaterdomain.Outcome, error)
	Terminal(context.Context, []byte) (updaterdomain.Outcome, error)
}

// ClosedTarget proves that the original dispatch installed the expected
// target and independently observes the closed profile after child exit.
type ClosedTarget interface {
	Installed(ctx context.Context, op release.Operation, record string, child release.HelperSelfIdentity) (updaterdomain.Closure, error)
}

// ClosedObserver supplies all observations for one closed transfer.
type ClosedObserver interface {
	ClosedChecks
	ClosedTarget
}

// ClosedTransfer completes a single admitted transfer and verifies its outcome.
type ClosedTransfer interface {
	Complete(ctx context.Context, session *updaterdomain.ClosedCommand, input []byte, record string, observer ClosedObserver) (release.HelperSelfIdentity, error)
}

// LiveProtocols binds one frozen request of a running desktop for its sender.
type LiveProtocols interface {
	BindLive(context.Context, []byte) (LiveProtocol, error)
}

type LiveProtocol interface {
	Request(context.Context) (release.HelperRequest, error)
	// ConfirmLive accepts the complete acknowledgement of this request only. The
	// code is that of a refusal, and empty when the helper waits for the desktop.
	ConfirmLive(ctx context.Context, ack []byte) (code string, err error)
	// Refusal accepts only the terminal line of that same refusal.
	Refusal(ctx context.Context, code string, data []byte) (updaterdomain.Outcome, error)
}
