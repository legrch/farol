package capability

import (
	"context"

	clientport "github.com/legrch/farol/apps/engine/modules/computer/app/ports/client"
	"github.com/legrch/farol/apps/engine/modules/computer/domain"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/authority"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/connector"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/identity"
)

type WithApprovalParams struct {
	Publication identity.Publication
	Inspect     func(*authority.Approval) error
}

// ConnectorSettings is the standing Settings consent a connector Open joins.
// SettingsCurrent refuses unless the publication is the current Settings
// publication; it reads no Store. RefreshApproval renews the current
// approval before a new admission and serializes itself on the
// PublicationGate, so its caller must not hold that gate. WithApproval
// rechecks the publication and runs inspect under the hold of its current
// approval, nil when that was withdrawn (see CurrentOwnerApproval).
type ConnectorSettings interface {
	SettingsCurrent(context.Context, identity.Publication) error
	RefreshApproval(context.Context) error
	WithApproval(context.Context, WithApprovalParams) error
}

// PublicationGate serializes connector publication IO with the root's other
// host admission paths. HoldPublication runs fn holding the gate and
// releases it when fn returns; entry is not cancellable. The lock order is
// connector admission -> publication gate.
// HoldWithdrawal gives a withdrawal the same gate through its readback. It
// waits a bounded time for ChatGPT and runs fn without the gate after that: a
// holder that hangs never keeps a right alive. Claude has closed its own doors
// by then, so its withdrawal waits for the gate. The callback gets a fresh
// bounded context independent of the caller and the wait.
type PublicationGate interface {
	HoldPublication(fn func() error) error
	HoldWithdrawal(ctx context.Context, fn func(context.Context) error) error
}

// ConnectorParticipant is the participant owner one Open constructs: it
// publishes or resumes the participant once, exports the execution ceiling,
// observes reconnection, and is the slot's ConnectorOwner afterwards.
type ConnectorParticipant interface {
	ConnectorOwner
	Publish(context.Context) error
	Resume(context.Context) error
	ExecutionCeiling(context.Context) (*connector.ExecutionCeiling, error)
	Reconnect(context.Context) (*authority.Binding, error)
}

type GuardResult[A any] struct {
	Attachment A
	Revocation ConnectorRevocation
}

type GuardParams struct {
	Host        connector.Host
	Publication identity.Publication
	Fence       uint64
}

type OwnerParams[A any] struct {
	Attachment A
	Launch     ConnectorLaunch
}

type RouteParams[A, S any] struct {
	Attachment A
	Slot       S
	Ceiling    connector.ExecutionCeiling
}

type ConnectorStartParams[A any] struct {
	Attachment A
	Binding    identity.Binding
}

// ConnectorParts builds the host parts of one slot that the Open never
// inspects. A is the slot's attachment, built by Guard and handed back to
// every later call. S is the slot itself, which the socket handlers are bound
// to; it is temporary and goes when the handlers are rekeyed to the
// attachment (P6).
//
// Guard builds the slot's host guard for the exact host and publication.
// Owner constructs the participant owner; it performs no persistence. Route
// builds the execution route and socket methods over the published ceiling. Start
// starts the slot's endpoint under the backend lifetime; the endpoint of a
// failed start is still returned. AttachRenewal makes the slot's renewal the
// root's current one, and Renew makes one bounded renewal attempt.
type ConnectorParts[A, S any] interface {
	Guard(GuardParams) *GuardResult[A]
	Owner(OwnerParams[A]) (ConnectorParticipant, error)
	Route(RouteParams[A, S]) error
	Start(context.Context, ConnectorStartParams[A]) (clientport.ConnectorTransport, error)
	AttachRenewal(A)
	Renew(context.Context, A) error
}

type ShellResult struct {
	Selection ShellSelection
	Reason    domain.NativeRefusalReason
}
type ShellSource interface {
	Shell() ShellResult
}
type Slots[A any] interface {
	Sessions() A
}
type LockFactory[G any] interface {
	NewGuard() G
}
type Lifetimes[T any] interface {
	Cancel(*T)
	Settle(*T) error
}
type LogCloser interface {
	Close()
}
