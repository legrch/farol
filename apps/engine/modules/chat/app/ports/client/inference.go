package client

import (
	"context"

	"github.com/legrch/farol/apps/engine/modules/chat/domain/inference"
)

// InferenceClock observes the bounded time of one operation.
type InferenceClock interface{ NowMillis() uint64 }

// InferenceDeadline derives a bounded child of the caller context for every operation
// port. The owning infrastructure supplies the clock-based implementation.
type InferenceDeadline interface {
	Limit(context.Context, uint64) (context.Context, context.CancelFunc, error)
}

// InferenceCredentials acquires the one selected credential of an operation.
type InferenceCredentials interface {
	Acquire(context.Context, inference.Selection) (inference.Credential, error)
}

type InferenceTransport interface {
	// Preflight performs bounded, deterministic wire validation without IO,
	// credentials, clock reads or owner reentry. It must use the same immutable
	// request grammar as Infer. The service supplies a detached copy of Input.
	Preflight(inference.Dispatch) error
	Infer(context.Context, inference.Credential, inference.Dispatch) inference.Outcome
}

// InferenceAuthority pins the original consent/selection/lease. The complete callback is
// synchronous, serialized with withdrawal, and performs no IO or owner reentry.
// A physical delivery adapter must check this same authority before its own write.
type InferenceAuthority interface {
	WithCurrent(context.Context, inference.Binding, func() error) error
}

// InferencePublication performs bounded in-memory publication under the
// authority's gate.
// Host/socket IO belongs to the separately authorized delivery composition.
// Any error after entry may follow a publication; it is UNKNOWN, never retried.
type InferencePublication interface {
	Publish(inference.Binding, inference.Outcome) error
}

// InferenceIntents writes the bytes of one reservation intent: the original
// binding together with the exact request. Their digest is what the ledger
// holds, so one operation always has the same bytes.
type InferenceIntents interface {
	Intent(inference.Binding, inference.Dispatch) ([]byte, error)
}
