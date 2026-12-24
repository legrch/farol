package capability

import (
	"context"

	"github.com/legrch/farol/apps/engine/modules/computer/app/ports/client"
	"github.com/legrch/farol/apps/engine/modules/computer/app/ports/peer"
	"github.com/legrch/farol/apps/engine/modules/computer/app/ports/repo"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/authority"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/connector"
)

// ConnectorSettings is the standing Settings consent a connector Open joins.
// SettingsCurrent refuses unless the publication is the current Settings
// publication; it reads no Store. RefreshApproval renews the current
// approval before a new admission and serializes itself on the
// PublicationGate, so its caller must not hold that gate. WithApproval
// rechecks the publication and runs inspect under the hold of its current
// approval, nil when that was withdrawn (see CurrentOwnerApproval).
type ConnectorSettings interface {
	SettingsCurrent(context.Context, connector.Publication) error
	RefreshApproval(context.Context) error
	WithApproval(context.Context, connector.Publication, func(*authority.Approval) error) error
}

// PublicationGate serializes connector publication IO with the root's other
// host admission paths. HoldPublication runs fn holding the gate and
// releases it when fn returns; entry is not cancellable. The lock order is
// connector admission -> publication gate.
type PublicationGate interface {
	HoldPublication(fn func() error) error
}

// ConnectorParticipant is the participant owner one Open constructs: it
// publishes or resumes the participant once, exports the execution ceiling,
// observes reconnection, and is the slot's ConnectorOwner afterwards.
type ConnectorParticipant interface {
	ConnectorOwner
	Publish(context.Context) error
	Resume(context.Context) error
	ExecutionCeiling(context.Context) (*ConnectorExecutionCeiling, error)
	Reconnect(context.Context) (*peer.TaskBinding, error)
}

// ConnectorParts builds the host parts of one slot that the Open never
// inspects. A is the slot's attachment, built by Guard and handed back to
// every later call. S is the slot itself, which the socket handlers are bound
// to; it is temporary and goes when the handlers are rekeyed to the
// attachment (P6).
//
// Guard builds the slot's host guard for the exact host and publication.
// Owner constructs the participant owner; it performs no persistence. Route
// builds the execution route and socket methods over the published ceiling
// and returns the selected provider read the Open reports, if any. Start
// starts the slot's endpoint under the backend lifetime; the endpoint of a
// failed start is still returned. AttachRenewal makes the slot's renewal the
// root's current one, and Renew makes one bounded renewal attempt.
type ConnectorParts[A, S any] interface {
	Guard(host repo.ConnectorHost, publication connector.Publication, fence uint64) (A, ConnectorRevocation)
	Owner(A, repo.ConnectorLaunch) (ConnectorParticipant, error)
	Route(A, S, ConnectorExecutionCeiling) (*connector.CodexRead, error)
	Start(context.Context, A, connector.Binding) (client.ConnectorTransport, error)
	AttachRenewal(A)
	Renew(context.Context, A) error
}
